//go:build !windows

package browser

// BringWindowByTitleToFront is a no-op on non-Windows platforms.
func BringWindowByTitleToFront(substr string) bool {
	return false
}
