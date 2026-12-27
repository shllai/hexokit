// Package fsatomic provides crash-safe file writes for run-kit's JSON/YAML
// file stores (push, remote, snapshot). Constitution §II keeps state in plain
// files rather than a database, which makes torn writes a real corruption
// vector — WriteFile guarantees readers see either the old contents or the
// complete new contents, never a partially-written file.
package fsatomic

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// maxTmpAttempts bounds the temp-name collision retry loop; collisions only
// occur against litter from a crashed earlier run with the same pid.
const maxTmpAttempts = 100

const tmpMarker = ".tmp-"

// WriteFile writes data to path via a temp file in the same directory
// followed by an atomic rename, so a crash mid-write can never leave a
// partially-written/corrupt file at path. perm applies at file creation and
// is reduced by the process umask, exactly like os.WriteFile — an explicit
// chmod would silently widen permissions on hardened-umask hosts. On any
// failure the temp file is removed. The parent directory must already exist.
func WriteFile(path string, data []byte, perm os.FileMode) error {
	return writeFile(path, data, perm, false, os.Rename)
}

// WriteFileSync writes data to path with full crash-safe durability: temp file
// write, f.Sync(), f.Close(), atomic os.Rename(), and parent dir.Sync().
// Callers needing durable-before-ack semantics (Constitution §II) use this.
func WriteFileSync(path string, data []byte, perm os.FileMode) error {
	return writeFile(path, data, perm, true, os.Rename)
}

// WriteFileExclusive publishes a complete file, returning fs.ErrExist if the
// destination is already taken. The destination's filesystem must support
// hard links.
func WriteFileExclusive(path string, data []byte, perm os.FileMode) error {
	return writeFile(path, data, perm, false, func(temp, final string) error {
		if err := os.Link(temp, final); err != nil {
			return err
		}
		os.Remove(temp)
		return nil
	})
}

func writeFile(path string, data []byte, perm os.FileMode, syncDurably bool, publish func(string, string) error) error {
	var tmp *os.File
	var tmpName string
	for attempt := 0; ; attempt++ {
		tmpName = tempName(path, os.Getpid(), attempt)
		f, err := os.OpenFile(tmpName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
		if err == nil {
			tmp = f
			break
		}
		if !errors.Is(err, fs.ErrExist) || attempt >= maxTmpAttempts {
			return err
		}
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if syncDurably {
		if err := tmp.Sync(); err != nil {
			tmp.Close()
			os.Remove(tmpName)
			return err
		}
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := publish(tmpName, path); err != nil {
		os.Remove(tmpName)
		return err
	}
	if syncDurably {
		if err := syncParentDir(filepath.Dir(path)); err != nil {
			return err
		}
	}
	return nil
}

func syncParentDir(dirPath string) error {
	dir, err := os.Open(dirPath)
	if err != nil {
		return err
	}
	syncErr := dir.Sync()
	closeErr := dir.Close()
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

// CleanTempFiles removes orphaned .tmp-* sibling files created by WriteFile or
// WriteFileSync for path. Callers must hold the same file lock as writers.
func CleanTempFiles(path string) error {
	paths, err := TempFiles(path)
	if err != nil {
		return err
	}
	for _, p := range paths {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

func tempName(path string, pid, attempt int) string {
	return fmt.Sprintf("%s%s%d-%d", path, tmpMarker, pid, attempt)
}

// TempFiles lists the regular sibling files named by WriteFile for path.
// Callers removing them must hold the same lock as writers.
func TempFiles(path string) ([]string, error) {
	dir, base := filepath.Dir(path), filepath.Base(path)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, entry := range entries {
		if entry.Type().IsRegular() && isTempName(entry.Name(), base) {
			paths = append(paths, filepath.Join(dir, entry.Name()))
		}
	}
	return paths, nil
}

func isTempName(name, base string) bool {
	suffix, ok := strings.CutPrefix(name, base+tmpMarker)
	if !ok {
		return false
	}
	pidText, attemptText, ok := strings.Cut(suffix, "-")
	if !ok {
		return false
	}
	pid, pidErr := strconv.Atoi(pidText)
	attempt, attemptErr := strconv.Atoi(attemptText)
	return pidErr == nil && attemptErr == nil && pid > 0 && attempt >= 0 &&
		attempt <= maxTmpAttempts && name == tempName(base, pid, attempt)
}
