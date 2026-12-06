//go:build !windows

package updater

import (
	"os"
	"os/exec"
	"syscall"
	"time"
)

func waitProcessExit(pid int, timeout time.Duration) {
	if pid <= 0 {
		return
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err != nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func detachCmd(cmd *exec.Cmd) {
	_ = cmd
}

func clearReadOnlyAttr(path string) {
	_ = os.Chmod(path, 0o755)
}

func showUpdateErrorDialog(title, msg string) {
	_, _ = title, msg
}
