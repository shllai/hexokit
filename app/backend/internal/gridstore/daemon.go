package gridstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"hexokit/internal/apphome"
	"hexokit/internal/fsatomic"
	"hexokit/internal/hexomux"
)

const (
	defaultDaemonStartTimeout = 5 * time.Second
	defaultDialTimeout        = 2 * time.Second
	daemonPollInterval        = 25 * time.Millisecond
	muxLockTimeout            = 5 * time.Second
	muxLockPoll               = 10 * time.Millisecond
)

// MuxManager supervises lazy per-workspace hexomuxd instances addressed by mux_id.
// Empty workspaces and non-terminal tabs never start hexomuxd; running hexomuxd
// processes are spawned in their own session (Setsid) so they survive Go daemon
// restarts and shutdowns (Constitution II & VI).
type MuxManager struct {
	resolver     hexomux.SocketResolver
	muxDir       string
	binPath      string
	dialOpts     hexomux.DialOptions
	startTimeout time.Duration
}

// NewDefaultMuxManager constructs a MuxManager using apphome.MuxDir().
func NewDefaultMuxManager() *MuxManager {
	return &MuxManager{
		resolver:     hexomux.StateDirResolver{},
		dialOpts:     hexomux.DialOptions{Capabilities: hexomux.CapAllV1, ClientName: "hexokit-gridstore"},
		startTimeout: defaultDaemonStartTimeout,
	}
}

// NewMuxManager constructs a MuxManager rooted at muxDir (used in tests and custom layouts).
func NewMuxManager(muxDir, binPath string) *MuxManager {
	return &MuxManager{
		resolver:     hexomux.BaseDirResolver{BaseDir: muxDir},
		muxDir:       muxDir,
		binPath:      binPath,
		dialOpts:     hexomux.DialOptions{Capabilities: hexomux.CapAllV1, ClientName: "hexokit-gridstore"},
		startTimeout: defaultDaemonStartTimeout,
	}
}

// SocketPath validates muxID and returns its hexomux.sock path.
func (m *MuxManager) SocketPath(muxID string) (string, error) {
	if err := hexomux.ValidateMuxID(muxID); err != nil {
		return "", err
	}
	return m.resolver.SocketPath(muxID)
}

// StateDir returns <muxDir>/<mux_id> after validating muxID.
func (m *MuxManager) StateDir(muxID string) (string, error) {
	sockPath, err := m.SocketPath(muxID)
	if err != nil {
		return "", err
	}
	return filepath.Dir(sockPath), nil
}

func (m *MuxManager) resolvedMuxDir() (string, error) {
	if m.muxDir != "" {
		return m.muxDir, nil
	}
	return apphome.MuxDir()
}

// StartLockPath returns <muxDir>/<mux_id>.start.lock after validating muxID.
func (m *MuxManager) StartLockPath(muxID string) (string, error) {
	if err := hexomux.ValidateMuxID(muxID); err != nil {
		return "", err
	}
	dir, err := m.resolvedMuxDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, muxID+".start.lock"), nil
}

// IsSocketPresent reports whether hexomux.sock exists for muxID without dialing or spawning.
func (m *MuxManager) IsSocketPresent(muxID string) bool {
	sockPath, err := m.SocketPath(muxID)
	if err != nil {
		return false
	}
	_, err = os.Stat(sockPath)
	return err == nil
}

// DialExisting connects to an already-running hexomuxd socket without ever spawning one.
func (m *MuxManager) DialExisting(ctx context.Context, muxID string) (*hexomux.Client, error) {
	sockPath, err := m.SocketPath(muxID)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(sockPath); err != nil {
		return nil, err
	}
	dialCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		dialCtx, cancel = context.WithTimeout(ctx, defaultDialTimeout)
		defer cancel()
	}
	return hexomux.Dial(dialCtx, sockPath, m.dialOpts)
}

// EnsureRunning returns an active HMXP client for muxID, lazily spawning a
// detached hexomuxd (--state-dir <dir> --shards 2 [--no-manifest]) if not running.
func (m *MuxManager) EnsureRunning(ctx context.Context, muxID string, ephemeral bool) (*hexomux.Client, error) {
	if err := hexomux.ValidateMuxID(muxID); err != nil {
		return nil, err
	}

	if c, err := m.tryDialPing(ctx, muxID); err == nil {
		return c, nil
	}

	muxRoot, err := m.resolvedMuxDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(muxRoot, dirMode); err != nil {
		return nil, fmt.Errorf("gridstore: mkdir mux root: %w", err)
	}
	lockPath, err := m.StartLockPath(muxID)
	if err != nil {
		return nil, err
	}
	unlock, err := fsatomic.AcquireLock(lockPath, muxLockTimeout, muxLockPoll)
	if err != nil {
		return nil, err
	}
	defer unlock()

	// Double-check after acquiring lock in case another caller just spawned hexomuxd.
	if c, err := m.tryDialPing(ctx, muxID); err == nil {
		return c, nil
	}

	stateDir, err := m.StateDir(muxID)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(stateDir, dirMode); err != nil {
		return nil, fmt.Errorf("gridstore: mkdir mux state %s: %w", muxID, err)
	}

	bin, err := m.resolveBinary()
	if err != nil {
		return nil, err
	}

	argv := []string{"--state-dir", stateDir, "--shards", "2"}
	if ephemeral {
		argv = append(argv, "--no-manifest")
	}

	// Context is Background intentionally: hexomuxd runs detached (Setsid) so
	// it survives Go daemon restarts/shutdowns per Constitution §II & §VI.
	cmd := exec.CommandContext(context.Background(), bin, argv...)
	cmd.Stdin = nil
	logFile, logErr := os.OpenFile(filepath.Join(stateDir, "hexomuxd.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, fileMode)
	if logErr == nil {
		cmd.Stdout = logFile
		cmd.Stderr = logFile
	} else {
		cmd.Stdout = io.Discard
		cmd.Stderr = io.Discard
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		if logFile != nil {
			_ = logFile.Close()
		}
		return nil, fmt.Errorf("gridstore: start hexomuxd for %s: %w", muxID, err)
	}
	if logFile != nil {
		_ = logFile.Close()
	}
	_ = os.WriteFile(filepath.Join(stateDir, "hexomuxd.pid"), []byte(fmt.Sprintf("%d\n", cmd.Process.Pid)), fileMode)
	go func() { _ = cmd.Wait() }()

	waitTimeout := m.startTimeout
	if waitTimeout <= 0 {
		waitTimeout = defaultDaemonStartTimeout
	}
	deadline := time.Now().Add(waitTimeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}

	var lastErr error
	for {
		c, err := m.tryDialPing(ctx, muxID)
		if err == nil {
			return c, nil
		}
		lastErr = err
		if time.Now().After(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(daemonPollInterval):
		}
	}
	if lastErr == nil {
		lastErr = errors.New("socket did not become ready")
	}
	return nil, fmt.Errorf("gridstore: timed out waiting for hexomuxd %s: %w", muxID, lastErr)
}

func (m *MuxManager) tryDialPing(ctx context.Context, muxID string) (*hexomux.Client, error) {
	pingCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	c, err := m.DialExisting(pingCtx, muxID)
	if err != nil {
		return nil, err
	}
	if _, err := c.Ping(pingCtx); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

func (m *MuxManager) resolveBinary() (string, error) {
	if m.binPath != "" {
		return m.binPath, nil
	}
	bin, err := exec.LookPath("hexomuxd")
	if err != nil {
		return "", fmt.Errorf("gridstore: locate hexomuxd: %w", err)
	}
	return bin, nil
}

// Stop terminates the detached hexomuxd recorded in hexomuxd.pid for muxID
// (SIGTERM to process group and PID, escalating to SIGKILL after 2s) and
// removes stale hexomuxd.pid / hexomux.sock files best-effort.
func (m *MuxManager) Stop(muxID string) error {
	if err := hexomux.ValidateMuxID(muxID); err != nil {
		return err
	}
	stateDir, err := m.StateDir(muxID)
	if err != nil {
		return err
	}
	pidPath := filepath.Join(stateDir, "hexomuxd.pid")
	sockPath := filepath.Join(stateDir, "hexomux.sock")

	data, err := os.ReadFile(pidPath)
	if err != nil {
		if os.IsNotExist(err) {
			_ = os.Remove(sockPath)
			return nil
		}
		return fmt.Errorf("gridstore: read hexomuxd.pid for %s: %w", muxID, err)
	}

	pid, perr := strconv.Atoi(strings.TrimSpace(string(data)))
	if perr == nil && pid > 0 && syscall.Kill(pid, 0) == nil {
		_ = syscall.Kill(-pid, syscall.SIGTERM)
		_ = syscall.Kill(pid, syscall.SIGTERM)
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if syscall.Kill(pid, 0) != nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if syscall.Kill(pid, 0) == nil {
			_ = syscall.Kill(-pid, syscall.SIGKILL)
			_ = syscall.Kill(pid, syscall.SIGKILL)
			killDeadline := time.Now().Add(500 * time.Millisecond)
			for time.Now().Before(killDeadline) {
				if syscall.Kill(pid, 0) != nil {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
		}
	}

	_ = os.Remove(pidPath)
	_ = os.Remove(sockPath)
	return nil
}

// StopForTest terminates the detached hexomuxd recorded in hexomuxd.pid for
// muxID (used by test t.Cleanup hooks so no hexomuxd processes outlive tests).
func (m *MuxManager) StopForTest(muxID string) {
	_ = m.Stop(muxID)
}
