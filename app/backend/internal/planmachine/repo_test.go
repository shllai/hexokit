package planmachine

import (
	"context"
	"errors"
	"testing"

	"hexokit/internal/hop"
)

func TestResolveRepoRoot(t *testing.T) {
	registry := func(context.Context) (hop.ListResult, error) {
		return hop.ListResult{Status: hop.StatusReady, Repos: []hop.Repo{{Name: "hexokit", Path: "/code/hexokit"}}}, nil
	}
	noRegistry := func(context.Context) (hop.ListResult, error) { return hop.ListResult{}, errors.New("no hop") }
	root := func(path string) func(context.Context, string) (string, error) {
		return func(context.Context, string) (string, error) { return path, nil }
	}
	tests := []struct {
		name, label, def string
		src              RepoSources
		want             string
		wantErr          bool
	}{
		{name: "label from hop", label: "HexoKit", src: RepoSources{registry, root("/op")}, want: "/code/hexokit"},
		{name: "default repo", def: "hexokit", src: RepoSources{registry, root("/op")}, want: "/code/hexokit"},
		{name: "absolute label", label: "/abs/repo", src: RepoSources{noRegistry, root("")}, want: "/abs/repo"},
		{name: "unknown label falls back", label: "other", src: RepoSources{registry, root("/op\n")}, want: "/op"},
		{name: "no label falls back", src: RepoSources{noRegistry, root("/op")}, want: "/op"},
		{name: "unknown label, no root", label: "other", src: RepoSources{registry, root("")}, wantErr: true},
		{name: "nothing to go on", src: RepoSources{registry, root("")}, wantErr: true},
	}
	for _, tc := range tests {
		got, err := ResolveRepoRoot(context.Background(), tc.src, "ws", tc.label, tc.def)
		if got != tc.want || (err != nil) != tc.wantErr {
			t.Errorf("%s: got %q err=%v, want %q wantErr=%v", tc.name, got, err, tc.want, tc.wantErr)
		}
	}
}
