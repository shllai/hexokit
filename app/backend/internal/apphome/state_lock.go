package apphome

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"hexokit/internal/buildid"
	"hexokit/internal/filelock"
)

const stateHomeLockTimeout = 5 * time.Second

// LockStateHome serializes context publication with migration. On channels with
// legacy fallback enabled, both homes share the parent inode (stateRoot); on
// isolated canary channels, a channel-scoped lock file avoids flock contention
// with stable hexokit. Closing the returned file releases the lock.
func LockStateHome(ctx context.Context) (*os.File, error) {
	root, err := stateRoot()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	var lock *os.File
	if buildid.Current().UseLegacyHomeFallback {
		lock, err = os.Open(root)
	} else {
		lockPath := filepath.Join(root, "."+ActiveName()+".lock")
		lock, err = os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	}
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, stateHomeLockTimeout)
	defer cancel()
	if err := filelock.Exclusive(ctx, lock); err != nil {
		lock.Close()
		return nil, fmt.Errorf("state home lock: %w", err)
	}
	return lock, nil
}
