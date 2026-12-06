//go:build windows

package updater

import (
	"os"
	"os/exec"
	"syscall"
	"time"
	"unsafe"
)

var (
	modKernel32               = syscall.NewLazyDLL("kernel32.dll")
	procOpenProcess           = modKernel32.NewProc("OpenProcess")
	procWaitForSingleObject   = modKernel32.NewProc("WaitForSingleObject")
	procCloseHandle           = modKernel32.NewProc("CloseHandle")
	modUser32                 = syscall.NewLazyDLL("user32.dll")
	procMessageBoxW           = modUser32.NewProc("MessageBoxW")
)

const (
	winProcessSynchronize   = 0x00100000
	winCreateNewProcessGrp  = 0x00000200
	winFileAttrReadOnly     = 0x00000001
	winInvalidFileAttrs     = ^uint32(0)
	winMBIconError          = 0x00000010
	winMBTopMost            = 0x00040000
)

func waitProcessExit(pid int, timeout time.Duration) {
	if pid <= 0 {
		return
	}
	h, _, _ := procOpenProcess.Call(winProcessSynchronize, 0, uintptr(uint32(pid)))
	if h == 0 {
		// Process already exited or inaccessible.
		return
	}
	defer procCloseHandle.Call(h)

	ms := uint32(timeout.Milliseconds())
	if ms == 0 {
		ms = 10000
	}
	_, _, _ = procWaitForSingleObject.Call(h, uintptr(ms))
}

func detachCmd(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: winCreateNewProcessGrp,
	}
}

func clearReadOnlyAttr(path string) {
	p, err := syscall.UTF16PtrFromString(path)
	if err == nil {
		attrs, aErr := syscall.GetFileAttributes(p)
		if aErr == nil && attrs != winInvalidFileAttrs && (attrs&winFileAttrReadOnly) != 0 {
			_ = syscall.SetFileAttributes(p, attrs&^winFileAttrReadOnly)
		}
	}
	_ = os.Chmod(path, 0o755)
}

func showUpdateErrorDialog(title, msg string) {
	tPtr, err1 := syscall.UTF16PtrFromString(title)
	mPtr, err2 := syscall.UTF16PtrFromString(msg)
	if err1 != nil || err2 != nil {
		return
	}
	_, _, _ = procMessageBoxW.Call(
		0,
		uintptr(unsafe.Pointer(mPtr)),
		uintptr(unsafe.Pointer(tPtr)),
		winMBIconError|winMBTopMost,
	)
}
