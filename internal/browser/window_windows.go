//go:build windows

package browser

import (
	"strings"
	"syscall"
	"unsafe"
)

var (
	user32                = syscall.NewLazyDLL("user32.dll")
	procEnumWindows       = user32.NewProc("EnumWindows")
	procGetWindowTextW    = user32.NewProc("GetWindowTextW")
	procIsWindowVisible   = user32.NewProc("IsWindowVisible")
	procShowWindow        = user32.NewProc("ShowWindow")
	procSetForegroundWin  = user32.NewProc("SetForegroundWindow")
	procSetWindowPos      = user32.NewProc("SetWindowPos")
	procBringWindowToTop  = user32.NewProc("BringWindowToTop")
)

const (
	swRestore       = 9
	swpNoSize       = 0x0001
	swpNoMove       = 0x0002
	swpShowWindow   = 0x0040
	hwndTopMost     = ^uintptr(0)     // -1
	hwndNoTopMost   = ^uintptr(1)     // -2
)

// BringWindowByTitleToFront restores and raises any visible window whose title contains substr.
func BringWindowByTitleToFront(substr string) bool {
	if strings.TrimSpace(substr) == "" {
		return false
	}
	var targetHwnd uintptr
	cb := syscall.NewCallback(func(hwnd uintptr, lparam uintptr) uintptr {
		vis, _, _ := procIsWindowVisible.Call(hwnd)
		if vis == 0 {
			return 1
		}
		buf := make([]uint16, 256)
		n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if n == 0 {
			return 1
		}
		title := syscall.UTF16ToString(buf[:n])
		if strings.Contains(title, substr) {
			targetHwnd = hwnd
			return 0
		}
		return 1
	})
	_, _, _ = procEnumWindows.Call(cb, 0)
	if targetHwnd == 0 {
		return false
	}

	_, _, _ = procShowWindow.Call(targetHwnd, swRestore)
	// Briefly toggle TOPMOST -> NOTOPMOST to reliably surface above Edge/Chrome without staying pinned.
	_, _, _ = procSetWindowPos.Call(targetHwnd, hwndTopMost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpShowWindow)
	_, _, _ = procSetWindowPos.Call(targetHwnd, hwndNoTopMost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpShowWindow)
	_, _, _ = procBringWindowToTop.Call(targetHwnd)
	_, _, _ = procSetForegroundWin.Call(targetHwnd)
	return true
}
