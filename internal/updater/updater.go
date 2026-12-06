package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Manifest matches the latest.json published in GitHub Releases.
type Manifest struct {
	Version      string   `json:"version"`
	PublishedAt  string   `json:"published_at"`
	Notes        string   `json:"notes"`
	AssetName    string   `json:"asset_name"`
	SHA256       string   `json:"sha256"`
	DownloadURLs []string `json:"download_urls"`
}

// UpdateInfo describes the result of checking the remote release feed.
type UpdateInfo struct {
	CurrentVersion string   `json:"current_version"`
	LatestVersion  string   `json:"latest_version"`
	HasUpdate      bool     `json:"has_update"`
	PublishedAt    string   `json:"published_at"`
	Notes          string   `json:"notes"`
	AssetName      string   `json:"asset_name"`
	SHA256         string   `json:"sha256"`
	DownloadURLs   []string `json:"download_urls"`
	CheckedFrom    string   `json:"checked_from,omitempty"`
}

// UpdateStatus is exposed via REST/SSE to show live update check & download progress in the UI.
type UpdateStatus struct {
	State           string      `json:"state"` // "idle" | "checking" | "available" | "up_to_date" | "downloading" | "applying" | "restarting" | "error"
	CurrentVersion  string      `json:"current_version"`
	Message         string      `json:"message"`
	ProgressPct     int         `json:"progress_pct"`
	DownloadedBytes int64       `json:"downloaded_bytes"`
	TotalBytes      int64       `json:"total_bytes"`
	Info            *UpdateInfo `json:"info,omitempty"`
	Error           string      `json:"error,omitempty"`
}

// Options customizes update endpoint resolution and binary validation (useful in tests).
type Options struct {
	HTTPClient      *http.Client
	ManifestURLs    []string // Optional explicit manifest URLs overriding GitHub repo lookup
	VerifyPEHeader  bool     // Require "MZ" Windows PE header on downloaded binary
	SkipAPIFallback bool
}

// DefaultOptions returns production options for Windows executable updates.
func DefaultOptions() Options {
	return Options{
		HTTPClient: &http.Client{
			Timeout: 90 * time.Second,
		},
		VerifyPEHeader: true,
	}
}

// CompareSemver compares two version strings (e.g. "v2.1.0", "2.1.0-dev", "2.2.0").
// Returns 1 if a > b, -1 if a < b, 0 if equal. Release versions beat pre-release (-dev/-beta) of same core version.
func CompareSemver(a, b string) int {
	aCore, aPre := splitSemver(a)
	bCore, bPre := splitSemver(b)
	for i := 0; i < 3; i++ {
		if aCore[i] > bCore[i] {
			return 1
		}
		if aCore[i] < bCore[i] {
			return -1
		}
	}
	if aPre == "" && bPre != "" {
		return 1
	}
	if aPre != "" && bPre == "" {
		return -1
	}
	if aPre > bPre {
		return 1
	}
	if aPre < bPre {
		return -1
	}
	return 0
}

func splitSemver(v string) ([3]int, string) {
	s := strings.TrimSpace(v)
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "V")
	var pre string
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		pre = s[idx+1:]
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	var nums [3]int
	for i := 0; i < len(parts) && i < 3; i++ {
		n, _ := strconv.Atoi(parts[i])
		nums[i] = n
	}
	return nums, pre
}

func buildMirroredURLs(rawURL string, mirrors []string) []string {
	out := make([]string, 0, len(mirrors)+1)
	seen := make(map[string]bool)
	add := func(u string) {
		u = strings.TrimSpace(u)
		if u == "" || seen[u] {
			return
		}
		seen[u] = true
		out = append(out, u)
	}
	if len(mirrors) == 0 {
		add(rawURL)
		return out
	}
	for _, m := range mirrors {
		m = strings.TrimSpace(m)
		if m == "" {
			add(rawURL)
		} else {
			if !strings.HasSuffix(m, "/") {
				m += "/"
			}
			add(m + rawURL)
		}
	}
	add(rawURL)
	return out
}

// CheckLatest fetches latest.json from GitHub Releases (with multi-mirror failover and GitHub API fallback).
func CheckLatest(ctx context.Context, currentVersion, repo string, mirrors []string, opts Options) (UpdateInfo, error) {
	repo = strings.TrimSpace(repo)
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}

	var manifestURLs []string
	if len(opts.ManifestURLs) > 0 {
		manifestURLs = opts.ManifestURLs
	} else {
		if repo == "" || !strings.Contains(repo, "/") {
			return UpdateInfo{}, errors.New("未配置有效的 GitHub 更新仓库（格式：owner/repo）")
		}
		direct := fmt.Sprintf("https://github.com/%s/releases/latest/download/latest.json", repo)
		manifestURLs = buildMirroredURLs(direct, mirrors)
	}

	var lastErr error
	for _, u := range manifestURLs {
		m, err := fetchManifest(ctx, client, u)
		if err != nil {
			lastErr = err
			continue
		}
		if strings.TrimSpace(m.Version) == "" {
			lastErr = fmt.Errorf("manifest from %s missing version", u)
			continue
		}
		dlURLs := m.DownloadURLs
		if len(dlURLs) == 0 && repo != "" && m.AssetName != "" {
			tag := m.Version
			if !strings.HasPrefix(tag, "v") {
				tag = "v" + tag
			}
			dlURLs = []string{fmt.Sprintf("https://github.com/%s/releases/download/%s/%s", repo, tag, m.AssetName)}
		}
		return UpdateInfo{
			CurrentVersion: currentVersion,
			LatestVersion:  strings.TrimPrefix(strings.TrimSpace(m.Version), "v"),
			HasUpdate:      CompareSemver(m.Version, currentVersion) > 0,
			PublishedAt:    m.PublishedAt,
			Notes:          m.Notes,
			AssetName:      m.AssetName,
			SHA256:         strings.ToLower(strings.TrimSpace(m.SHA256)),
			DownloadURLs:   dlURLs,
			CheckedFrom:    u,
		}, nil
	}

	// Fallback: query GitHub Releases REST API directly if latest.json failed
	if !opts.SkipAPIFallback && repo != "" && strings.Contains(repo, "/") {
		info, err := fetchFromGitHubAPI(ctx, client, currentVersion, repo)
		if err == nil {
			return info, nil
		}
		lastErr = err
	}

	if lastErr == nil {
		lastErr = errors.New("无法连接到更新服务器")
	}
	return UpdateInfo{}, fmt.Errorf("检查更新失败: %w", lastErr)
}

func fetchManifest(ctx context.Context, client *http.Client, url string) (Manifest, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
	if err != nil {
		return Manifest{}, err
	}
	req.Header.Set("User-Agent", "contract-order-checker-updater/2.1")
	req.Header.Set("Cache-Control", "no-cache")

	resp, err := client.Do(req)
	if err != nil {
		return Manifest{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Manifest{}, fmt.Errorf("HTTP %d (%s)", resp.StatusCode, url)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return Manifest{}, err
	}
	var m Manifest
	if err := json.Unmarshal(body, &m); err != nil {
		return Manifest{}, fmt.Errorf("parse latest.json: %w", err)
	}
	return m, nil
}

func fetchFromGitHubAPI(ctx context.Context, client *http.Client, currentVersion, repo string) (UpdateInfo, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	apiURL := fmt.Sprintf("https://api.github.com/repos/%s/releases/latest", repo)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, apiURL, nil)
	if err != nil {
		return UpdateInfo{}, err
	}
	req.Header.Set("User-Agent", "contract-order-checker-updater/2.1")
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := client.Do(req)
	if err != nil {
		return UpdateInfo{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return UpdateInfo{}, fmt.Errorf("GitHub API HTTP %d", resp.StatusCode)
	}
	var rel struct {
		TagName     string `json:"tag_name"`
		PublishedAt string `json:"published_at"`
		Body        string `json:"body"`
		Assets      []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return UpdateInfo{}, err
	}
	var dlURL, assetName string
	for _, a := range rel.Assets {
		if strings.HasSuffix(strings.ToLower(a.Name), ".exe") {
			dlURL = a.BrowserDownloadURL
			assetName = a.Name
			break
		}
	}
	if dlURL == "" {
		return UpdateInfo{}, errors.New("最新 Release 中未找到 .exe 资产")
	}
	return UpdateInfo{
		CurrentVersion: currentVersion,
		LatestVersion:  strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v"),
		HasUpdate:      CompareSemver(rel.TagName, currentVersion) > 0,
		PublishedAt:    rel.PublishedAt,
		Notes:          rel.Body,
		AssetName:      assetName,
		DownloadURLs:   []string{dlURL},
		CheckedFrom:    apiURL,
	}, nil
}

// DownloadAndApply downloads the updated binary across mirrors, verifies PE magic + SHA-256,
// and atomically swaps exePath (renaming the running exe to .old so Windows permits replacement without scripts).
func DownloadAndApply(
	ctx context.Context,
	exePath string,
	info UpdateInfo,
	mirrors []string,
	opts Options,
	onProgress func(downloaded, total int64),
) error {
	if exePath == "" {
		return errors.New("无法定位当前程序路径")
	}
	if len(info.DownloadURLs) == 0 {
		return errors.New("更新清单中缺少下载地址")
	}

	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 120 * time.Second}
	}

	candidates := make([]string, 0, len(info.DownloadURLs)*(len(mirrors)+1))
	seen := make(map[string]bool)
	for _, baseURL := range info.DownloadURLs {
		for _, u := range buildMirroredURLs(baseURL, mirrors) {
			if !seen[u] {
				seen[u] = true
				candidates = append(candidates, u)
			}
		}
	}

	newPath := exePath + ".new"
	oldPath := exePath + ".old"
	_ = os.Remove(newPath)

	var dlErr error
	downloadedOK := false
	for _, u := range candidates {
		dlErr = downloadVerifiedFile(ctx, client, u, newPath, info.SHA256, opts.VerifyPEHeader, onProgress)
		if dlErr == nil {
			downloadedOK = true
			break
		}
		_ = os.Remove(newPath)
	}
	if !downloadedOK {
		return fmt.Errorf("下载或校验更新包失败: %w", dlErr)
	}

	// Atomically swap running executable: Windows permits renaming a running .exe on the same volume.
	_ = os.Remove(oldPath)
	if err := os.Rename(exePath, oldPath); err != nil {
		_ = os.Remove(newPath)
		return fmt.Errorf("重命名旧版程序失败（请确保程序放在有写入权限的目录，如桌面或 D 盘）: %w", err)
	}
	if err := os.Rename(newPath, exePath); err != nil {
		// Roll back old binary so the user is never left without an executable!
		_ = os.Rename(oldPath, exePath)
		_ = os.Remove(newPath)
		return fmt.Errorf("替换新版程序失败（已自动回滚）: %w", err)
	}
	return nil
}

func downloadVerifiedFile(
	ctx context.Context,
	client *http.Client,
	url, destPath, expectedSHA256 string,
	verifyPE bool,
	onProgress func(downloaded, total int64),
) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "contract-order-checker-updater/2.1")

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d (%s)", resp.StatusCode, url)
	}

	f, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}

	hasher := sha256.New()
	total := resp.ContentLength
	var downloaded int64
	buf := make([]byte, 32*1024)
	var headBytes [2]byte
	headRead := 0
	lastNotify := time.Now()

	for {
		n, rErr := resp.Body.Read(buf)
		if n > 0 {
			if headRead < 2 {
				for i := 0; i < n && headRead < 2; i++ {
					headBytes[headRead] = buf[i]
					headRead++
				}
			}
			if _, wErr := f.Write(buf[:n]); wErr != nil {
				f.Close()
				return wErr
			}
			_, _ = hasher.Write(buf[:n])
			downloaded += int64(n)
			if onProgress != nil && time.Since(lastNotify) >= 120*time.Millisecond {
				lastNotify = time.Now()
				onProgress(downloaded, total)
			}
		}
		if rErr == io.EOF {
			break
		}
		if rErr != nil {
			f.Close()
			return rErr
		}
	}
	if onProgress != nil {
		onProgress(downloaded, total)
	}
	if err := f.Close(); err != nil {
		return err
	}

	if downloaded == 0 {
		return errors.New("下载文件为空")
	}
	if verifyPE && (headRead < 2 || headBytes[0] != 'M' || headBytes[1] != 'Z') {
		return fmt.Errorf("下载内容不是有效的 Windows 可执行文件（可能镜像返回了错误页）")
	}
	if expectedSHA256 != "" {
		got := hex.EncodeToString(hasher.Sum(nil))
		if !strings.EqualFold(got, expectedSHA256) {
			return fmt.Errorf("SHA-256 校验失败: 期望 %s，实际 %s", expectedSHA256, got)
		}
	}
	return nil
}

// CleanupOldBinary removes any leftover .old executable created by a prior self-update.
func CleanupOldBinary(exePath string) {
	if exePath == "" {
		return
	}
	oldPath := exePath + ".old"
	if _, err := os.Stat(oldPath); err != nil {
		return
	}
	go func() {
		for i := 0; i < 8; i++ {
			if err := os.Remove(oldPath); err == nil || os.IsNotExist(err) {
				return
			}
			time.Sleep(400 * time.Millisecond)
		}
	}()
}

// RelaunchSelf starts the newly replaced executable in a detached subprocess.
func RelaunchSelf(exePath string) error {
	cmd := exec.Command(exePath)
	return cmd.Start()
}
