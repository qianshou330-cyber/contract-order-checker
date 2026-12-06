package browser

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Locate finds an installed Chromium-based browser (Edge preferred on Windows, Chrome on Linux).
func Locate(customPath string) (string, error) {
	customPath = strings.TrimSpace(customPath)
	if customPath != "" {
		if st, err := os.Stat(customPath); err == nil && !st.IsDir() {
			return customPath, nil
		}
	}

	var candidates []string
	switch runtime.GOOS {
	case "windows":
		pf := os.Getenv("ProgramFiles")
		pfx86 := os.Getenv("ProgramFiles(x86)")
		localApp := os.Getenv("LOCALAPPDATA")
		add := func(base string, parts ...string) {
			if base == "" {
				return
			}
			candidates = append(candidates, filepath.Join(append([]string{base}, parts...)...))
		}
		// Microsoft Edge (preinstalled on Win10/11)
		add(pfx86, "Microsoft", "Edge", "Application", "msedge.exe")
		add(pf, "Microsoft", "Edge", "Application", "msedge.exe")
		add(localApp, "Microsoft", "Edge", "Application", "msedge.exe")
		// Google Chrome
		add(pf, "Google", "Chrome", "Application", "chrome.exe")
		add(pfx86, "Google", "Chrome", "Application", "chrome.exe")
		add(localApp, "Google", "Chrome", "Application", "chrome.exe")
		// Fallback hardcoded standard paths
		candidates = append(candidates,
			`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
			`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
			`C:\Program Files\Google\Chrome\Application\chrome.exe`,
			`C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`,
		)
	case "darwin":
		candidates = []string{
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		}
	default:
		candidates = []string{
			"/usr/bin/google-chrome",
			"/usr/bin/google-chrome-stable",
			"/usr/bin/chromium",
			"/usr/bin/chromium-browser",
			"/usr/bin/microsoft-edge",
			"/opt/google/chrome/chrome",
		}
	}

	for _, p := range candidates {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}

	// Search PATH as fallback
	names := []string{"msedge", "msedge.exe", "chrome", "chrome.exe", "google-chrome", "chromium", "chromium-browser"}
	for _, name := range names {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}

	return "", errors.New("未在本机找到 Microsoft Edge 或 Google Chrome，请在设置中手动指定浏览器路径")
}
