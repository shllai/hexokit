package fsatomic

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWriteFileCreatesWithContentAndPerm(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := WriteFile(path, []byte(`{"a":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != `{"a":1}` {
		t.Errorf("content = %q", data)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("perm = %v, want 0600", info.Mode().Perm())
		}
	}
}

func TestWriteFileOverwritesAndLeavesNoTmpLitter(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	if err := WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(path, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if string(data) != "new" {
		t.Errorf("content = %q, want new", data)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "state.json" {
		t.Errorf("dir entries = %v, want only state.json", entries)
	}
}

func TestWriteFileMissingParentDirErrors(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "state.json")
	if err := WriteFile(path, []byte("x"), 0o644); err == nil {
		t.Error("write into a missing parent dir must error")
	}
}

func TestWriteFileSyncAndCleanTempFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "workspace.json")

	// Seed orphaned .tmp-* siblings from a crashed earlier PID plus an unrelated file.
	orphan1 := tempName(path, 99991, 0)
	orphan2 := tempName(path, 99992, 3)
	unrelated := filepath.Join(dir, "other.json.tmp-99991-0")
	for _, p := range []string{orphan1, orphan2, unrelated} {
		if err := os.WriteFile(p, []byte("litter"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if err := CleanTempFiles(path); err != nil {
		t.Fatalf("CleanTempFiles: %v", err)
	}
	if _, err := os.Stat(orphan1); !os.IsNotExist(err) {
		t.Errorf("orphan1 still exists: err=%v", err)
	}
	if _, err := os.Stat(orphan2); !os.IsNotExist(err) {
		t.Errorf("orphan2 still exists: err=%v", err)
	}
	if _, err := os.Stat(unrelated); err != nil {
		t.Errorf("unrelated file should remain intact: %v", err)
	}

	if err := WriteFileSync(path, []byte(`{"rev":1}`), 0o600); err != nil {
		t.Fatalf("WriteFileSync: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != `{"rev":1}` {
		t.Errorf("content = %q, want {\"rev\":1}", data)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("perm = %v, want 0600", info.Mode().Perm())
		}
	}
	leftovers, err := TempFiles(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(leftovers) != 0 {
		t.Errorf("unexpected temp leftovers: %v", leftovers)
	}
}
