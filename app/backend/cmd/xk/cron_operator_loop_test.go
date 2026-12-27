package main

import (
	"errors"
	"testing"

	"hexokit/internal/snapshot"
)

func TestBuildHostOperatorLoopFillsLoopWhenResolvable(t *testing.T) {
	hl, ok := buildHostOperatorLoop(func() (string, error) { return "/opt/rk", nil }, snapshot.NewStore(t.TempDir()))
	if !ok || hl == nil {
		t.Fatalf("buildHostOperatorLoop = (%v, %v), want non-nil true", hl, ok)
	}
}

func TestBuildHostOperatorLoopDisabledWhenBinaryUnresolvable(t *testing.T) {
	hl, ok := buildHostOperatorLoop(func() (string, error) { return "", errors.New("no executable") }, nil)
	if ok || hl != nil {
		t.Fatalf("buildHostOperatorLoop = (%v, %v), want nil false", hl, ok)
	}
}
