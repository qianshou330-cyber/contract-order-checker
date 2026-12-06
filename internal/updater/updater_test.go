package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"2.1.0", "2.1.0", 0},
		{"v2.2.0", "2.1.9", 1},
		{"2.10.0", "2.2.0", 1},
		{"2.1.0", "2.1.0-dev", 1},
		{"2.1.0-dev", "2.1.0", -1},
		{"1.9.9", "2.0.0", -1},
	}
	for _, tc := range cases {
		if got := CompareSemver(tc.a, tc.b); got != tc.want {
			t.Fatalf("CompareSemver(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestCheckDownloadVerifyAndAtomicSwap(t *testing.T) {
	fakeNewExe := append([]byte("MZ"), []byte("FAKE_NEW_WINDOWS_BINARY_PAYLOAD_v2.2.2")...)
	sum := sha256.Sum256(fakeNewExe)
	goodSHA := hex.EncodeToString(sum[:])

	var srvURL string
	mux := http.NewServeMux()
	mux.HandleFunc("/bad/latest.json", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "mirror down", http.StatusBadGateway)
	})
	mux.HandleFunc("/good/latest.json", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(Manifest{
			Version:      "2.2.2",
			PublishedAt:  "2026-12-06T06:00:00Z",
			Notes:        "双阶段安全自更新",
			AssetName:    "contract-order-checker-win64.exe",
			SHA256:       goodSHA,
			DownloadURLs: []string{srvURL + "/tampered.exe", srvURL + "/good.exe"},
		})
	})
	mux.HandleFunc("/tampered.exe", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("MZ_CORRUPTED_OR_TAMPERED_DATA"))
	})
	mux.HandleFunc("/good.exe", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(fakeNewExe)
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()
	srvURL = srv.URL

	// 1. CheckLatest should automatically skip failing first mirror and read second mirror
	opts := Options{
		HTTPClient:      srv.Client(),
		ManifestURLs:    []string{srvURL + "/bad/latest.json", srvURL + "/good/latest.json"},
		VerifyPEHeader:  true,
		SkipAPIFallback: true,
	}
	info, err := CheckLatest(context.Background(), "2.1.0", "owner/repo", nil, opts)
	if err != nil {
		t.Fatalf("CheckLatest failed: %v", err)
	}
	if !info.HasUpdate || info.LatestVersion != "2.2.2" || info.SHA256 != goodSHA {
		t.Fatalf("unexpected UpdateInfo: %+v", info)
	}

	// 2. DownloadAndApply should reject tampered first URL via SHA-256 and succeed in-place on second URL
	tmpDir := t.TempDir()
	exePath := filepath.Join(tmpDir, "checker.exe")
	if err := os.WriteFile(exePath, []byte("MZ_OLD_BINARY_v2.1.0"), 0o755); err != nil {
		t.Fatalf("write old exe: %v", err)
	}

	var progressCalls int
	res, err := DownloadAndApply(context.Background(), exePath, info, nil, opts, func(dl, total int64) {
		progressCalls++
	})
	if err != nil {
		t.Fatalf("DownloadAndApply failed: %v", err)
	}
	if res.Mode != "in_place" {
		t.Fatalf("expected in_place mode on normal writable dir, got %+v", res)
	}
	if progressCalls == 0 {
		t.Fatalf("expected progress callback invocations")
	}

	// Verify swapped binary matches fakeNewExe and unique .old.<pid> backup exists
	gotNew, err := os.ReadFile(exePath)
	if err != nil || string(gotNew) != string(fakeNewExe) {
		t.Fatalf("new exe content mismatch: err=%v got=%q", err, string(gotNew))
	}
	oldMatches, _ := filepath.Glob(exePath + ".old.*")
	if len(oldMatches) == 0 {
		t.Fatalf("expected unique .old.<pid> backup file")
	}
	gotOld, err := os.ReadFile(oldMatches[0])
	if err != nil || !strings.Contains(string(gotOld), "OLD_BINARY") {
		t.Fatalf("old exe backup mismatch: err=%v got=%q", err, string(gotOld))
	}

	// Verify CleanupOldBinary cleans up unique .old.<pid>
	cleanupStaleArtifactsSync(exePath)
	if remaining, _ := filepath.Glob(exePath + ".old.*"); len(remaining) != 0 {
		t.Fatalf("expected cleanup to remove .old.*, still have %v", remaining)
	}

	// 3. Reject when ALL download URLs have mismatched SHA-256 (must NOT overwrite original!)
	badInfo := info
	badInfo.DownloadURLs = []string{srvURL + "/tampered.exe"}
	if _, err := DownloadAndApply(context.Background(), exePath, badInfo, nil, opts, nil); err == nil {
		t.Fatalf("expected SHA-256 mismatch error")
	}
	stillGood, _ := os.ReadFile(exePath)
	if string(stillGood) != string(fakeNewExe) {
		t.Fatalf("original exe was corrupted after failed SHA-256 check!")
	}
}

func TestHelperHandoffAndDirectOverwriteFallback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX directory permission test runs on Linux/macOS")
	}

	fakeNewExe := append([]byte("MZ"), []byte("FAKE_V222_DIRECT_OVERWRITE_BINARY_CONTENT")...)
	sum := sha256.Sum256(fakeNewExe)
	goodSHA := hex.EncodeToString(sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(fakeNewExe)
	}))
	defer srv.Close()

	// Create a directory whose permissions (0555) block Rename/Create new files inside it
	// (mirroring cloud-sync rename locks), while the target binary itself remains writable (0644).
	lockedDir := filepath.Join(t.TempDir(), "synced_folder")
	if err := os.MkdirAll(lockedDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	exePath := filepath.Join(lockedDir, "checker.exe")
	if err := os.WriteFile(exePath, []byte("MZ_OLD_LOCKED_RENAME_BINARY"), 0o644); err != nil {
		t.Fatalf("write old exe: %v", err)
	}
	if err := os.Chmod(lockedDir, 0o555); err != nil {
		t.Fatalf("chmod lockedDir: %v", err)
	}
	defer func() { _ = os.Chmod(lockedDir, 0o755) }()

	info := UpdateInfo{
		CurrentVersion: "2.2.1",
		LatestVersion:  "2.2.2",
		HasUpdate:      true,
		SHA256:         goodSHA,
		DownloadURLs:   []string{srv.URL + "/good.exe"},
	}
	opts := Options{
		HTTPClient:      srv.Client(),
		VerifyPEHeader:  true,
		SkipAPIFallback: true,
	}

	// Stage 1 rename fails -> MUST automatically fall back to Stage 2 helper_handoff in %TEMP%!
	res, err := DownloadAndApply(context.Background(), exePath, info, nil, opts, nil)
	if err != nil {
		t.Fatalf("expected graceful helper_handoff fallback, got error: %v", err)
	}
	if res.Mode != "helper_handoff" || res.StagedPath == "" {
		t.Fatalf("expected Mode=helper_handoff with StagedPath, got %+v", res)
	}
	defer os.Remove(res.StagedPath)

	// Spawn a real short-lived process to verify waitProcessExit waits for PID exit
	waitCmd := exec.Command("sleep", "0.2")
	if err := waitCmd.Start(); err != nil {
		t.Fatalf("start sleep subprocess: %v", err)
	}
	go func() { _ = waitCmd.Wait() }()

	// Run Stage 2 helper (without relaunching fake binary) -> Strategy A & B fail due to 0555 dir,
	// Strategy C (direct O_WRONLY|O_TRUNC overwrite) succeeds and passes SHA-256 verification!
	start := time.Now()
	if err := runApplyUpdateHelper(res.StagedPath, exePath, waitCmd.Process.Pid, false); err != nil {
		t.Fatalf("runApplyUpdateHelper failed: %v", err)
	}
	if time.Since(start) < 200*time.Millisecond {
		t.Fatalf("helper did not wait for subprocess exit")
	}

	got, err := os.ReadFile(exePath)
	if err != nil || string(got) != string(fakeNewExe) {
		t.Fatalf("direct overwrite target mismatch: err=%v got=%q", err, string(got))
	}

	// CleanupOldBinary should remove the %TEMP% staging binary passed via --cleanup-temp
	cleanupStaleArtifactsSync(exePath, res.StagedPath)
	if _, err := os.Stat(res.StagedPath); !os.IsNotExist(err) {
		t.Fatalf("expected temp staged binary %s to be deleted", res.StagedPath)
	}
}
