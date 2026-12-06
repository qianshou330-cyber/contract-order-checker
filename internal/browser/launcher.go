package browser

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
)

// Instance represents a launched browser subprocess.
type Instance struct {
	Cmd        *exec.Cmd
	DebugPort  int
	ProfileDir string
}

// FindFreePort allocates an available local TCP port on 127.0.0.1.
func FindFreePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		return 0, fmt.Errorf("unexpected listener addr type %T", ln.Addr())
	}
	return addr.Port, nil
}

// DefaultProfileBase returns a writable per-user directory for isolated browser profiles.
func DefaultProfileBase() string {
	if runtime.GOOS == "windows" {
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			return filepath.Join(local, "ContractOrderChecker")
		}
	}
	if dir, err := os.UserCacheDir(); err == nil && dir != "" {
		return filepath.Join(dir, "ContractOrderChecker")
	}
	return filepath.Join(os.TempDir(), "ContractOrderChecker")
}

// LaunchTargetBrowser starts Edge/Chrome pointing at targetURL with remote debugging enabled.
func LaunchTargetBrowser(browserPath, targetURL, profileDir string, headless bool) (*Instance, error) {
	port, err := FindFreePort()
	if err != nil {
		return nil, fmt.Errorf("allocate debug port: %w", err)
	}
	if profileDir == "" {
		profileDir = filepath.Join(DefaultProfileBase(), "target-profile")
	}
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		return nil, fmt.Errorf("create browser profile dir: %w", err)
	}

	args := []string{
		"--remote-debugging-port=" + strconv.Itoa(port),
		"--remote-allow-origins=*",
		"--user-data-dir=" + profileDir,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-popup-blocking",
		"--disable-features=TranslateUI",
		"--window-size=1440,900",
	}
	if headless {
		args = append(args, "--headless=new", "--disable-gpu", "--no-sandbox")
	}
	args = append(args, targetURL)

	cmd := exec.Command(browserPath, args...)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start browser %s: %w", browserPath, err)
	}
	return &Instance{
		Cmd:        cmd,
		DebugPort:  port,
		ProfileDir: profileDir,
	}, nil
}

// LaunchAppWindow opens a standalone app-mode desktop window (no address bar or tabs) for our local UI.
func LaunchAppWindow(browserPath, appURL, profileDir string) (*exec.Cmd, error) {
	if profileDir == "" {
		profileDir = filepath.Join(DefaultProfileBase(), "ui-profile")
	}
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		return nil, fmt.Errorf("create ui profile dir: %w", err)
	}

	args := []string{
		"--app=" + appURL,
		"--user-data-dir=" + profileDir,
		"--no-first-run",
		"--no-default-browser-check",
		"--window-size=1280,820",
		"--window-position=80,50",
	}
	cmd := exec.Command(browserPath, args...)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start app window: %w", err)
	}
	return cmd, nil
}

// Kill terminates the browser process if it is still running and reaps it cleanly.
func (i *Instance) Kill() {
	if i == nil || i.Cmd == nil || i.Cmd.Process == nil {
		return
	}
	_ = i.Cmd.Process.Kill()
	_ = i.Cmd.Wait()
}
