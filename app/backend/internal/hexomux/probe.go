package hexomux

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// CountActiveSockets counts live hexomuxd workspace socket directories under
// muxDir read-only without dialing or spawning any daemon. Missing directories
// return 0. When a hexomuxd.pid file exists with a dead PID (ESRCH), the
// socket entry is treated as stale and skipped.
func CountActiveSockets(muxDir string) int {
	if muxDir == "" {
		return 0
	}
	entries, err := os.ReadDir(muxDir)
	if err != nil {
		return 0
	}
	count := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(muxDir, entry.Name())
		sockPath := filepath.Join(dir, "hexomux.sock")
		if _, err := os.Stat(sockPath); err != nil {
			continue
		}
		if pidBytes, err := os.ReadFile(filepath.Join(dir, "hexomuxd.pid")); err == nil {
			pid, perr := strconv.Atoi(strings.TrimSpace(string(pidBytes)))
			if perr == nil && pid > 0 {
				if killErr := syscall.Kill(pid, 0); killErr != nil && !errors.Is(killErr, syscall.EPERM) {
					continue
				}
			}
		}
		count++
	}
	return count
}
