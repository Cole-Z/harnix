//go:build windows

package daemon

// pidAlive is best-effort on Windows; health check is authoritative.
func pidAlive(pid int) bool {
	return pid > 0
}
