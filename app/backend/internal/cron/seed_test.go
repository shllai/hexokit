package cron

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSeedOperatorLoopKeepsForeignOperatorTickUnmuted(t *testing.T) {
	dir := t.TempDir()
	body := strings.Replace(legacyTickYAML, "role: operator }", "role: operator, server: home }", 1)
	writeEntryFile(t, dir, "work", body)

	if seeded, err := SeedOperatorLoop(dir, "work", backoffBase); err != nil || !seeded {
		t.Fatalf("SeedOperatorLoop = %v, %v", seeded, err)
	}
	entries, diags := LoadEntries(filepath.Join(dir, "work.yaml"))
	if len(entries) != 3 || len(diags) != 0 || entries[0].ID != "a3f9" {
		t.Fatalf("entries = %+v, diagnostics = %+v", entries, diags)
	}
	if got := entries[0]; got.Muted || !got.Pinned || got.Target.Server != "home" {
		t.Fatalf("foreign entry after seeding = %+v", got)
	}
}

func TestSweepOperatorLoopEntriesRemovesLoopAndPreservesUserAndUnmutedFab(t *testing.T) {
	dir := t.TempDir()
	// Absent file is a no-op and creates nothing.
	if removed, err := SweepOperatorLoopEntries(dir, "absent"); err != nil || len(removed) != 0 {
		t.Fatalf("absent sweep = (%v, %v)", removed, err)
	}

	writeEntryFile(t, dir, "work", `entries:
  - id: lp01
    name: operator loop
    run: operator-loop
    schedule: {kind: backoff, min: 3m, max: 24m}
    pinned: true
  - id: u10m
    name: user every
    payload: "check status"
    schedule: {kind: every, interval: 10m}
    target: {kind: role, role: operator}
  - id: fab1
    name: fab tick
    payload: operator tick
    schedule: {kind: backoff, min: 3m, max: 24m}
    target: {kind: role, role: operator}
    pinned: true
`)

	removed, err := SweepOperatorLoopEntries(dir, "work")
	if err != nil {
		t.Fatalf("SweepOperatorLoopEntries: %v", err)
	}
	if len(removed) != 1 || removed[0] != "lp01" {
		t.Fatalf("removed = %v, want [lp01]", removed)
	}
	entries, diags := LoadEntries(filepath.Join(dir, "work.yaml"))
	if len(diags) != 0 || len(entries) != 2 {
		t.Fatalf("entries = %+v, diags = %+v", entries, diags)
	}
	if entries[0].ID != "u10m" || entries[1].ID != "fab1" {
		t.Errorf("remaining entries = %+v, want [u10m fab1]", entries)
	}

	// Second sweep is a no-op.
	if removed2, err := SweepOperatorLoopEntries(dir, "work"); err != nil || len(removed2) != 0 {
		t.Fatalf("second sweep = (%v, %v), want nil", removed2, err)
	}
}
