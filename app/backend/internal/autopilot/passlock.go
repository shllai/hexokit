package autopilot

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"hexokit/internal/operator"
	"hexokit/internal/validate"
)

const (
	passLockPrefix = "pass-"
	passLockSuffix = ".lock"
)

// passLockPath resolves <dir>/pass-<ws>.lock beside state.yaml so distinct
// workspaces execute passes concurrently without blocking each other.
func passLockPath(statePath, server string) (string, error) {
	ws := operator.ServerLabel(server)
	if msg := validate.ValidateServerName(ws); msg != "" {
		return "", operatorInvalid("invalid server name %q: %s", ws, msg)
	}
	return filepath.Join(filepath.Dir(statePath), passLockPrefix+ws+passLockSuffix), nil
}

// acquirePassLock takes the workspace's exclusive, non-blocking pass lock.
func acquirePassLock(statePath, server string) (release func(), busy bool, err error) {
	path, err := passLockPath(statePath, server)
	if err != nil {
		return nil, false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, false, fmt.Errorf("cannot create %s: %w", filepath.Dir(path), err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, fmt.Errorf("cannot open pass lock %s: %w", path, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, true, nil
		}
		return nil, false, fmt.Errorf("cannot lock %s: %w", path, err)
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, false, nil
}

func passLocked(env Env, fn func() (*StepResult, error)) (*StepResult, error) {
	if env.DryRun {
		return fn()
	}
	release, busy, err := acquirePassLock(env.StatePath, env.Server)
	if err != nil {
		return newResult(false), err
	}
	if busy {
		res := newResult(false)
		res.Busy = true
		return res, nil
	}
	defer release()
	return fn()
}
