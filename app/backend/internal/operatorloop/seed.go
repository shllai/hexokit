package operatorloop

import (
	"context"
	"os"
)

// StateFileExists reports whether state.yaml exists and holds any Attempt,
// Watch, or WorkspaceLastCheckAt entry for server — the switch
// cron.Deps.LoopSeed uses to seed the loop entry without spuriously seeding
// unrelated workspaces.
func StateFileExists(ctx context.Context, server string) bool {
	path, err := statePathFn(ctx, server)
	if err != nil {
		return false
	}
	if _, err := os.Stat(path); err != nil {
		return false
	}
	st, err := loadStateFn(path)
	if err != nil {
		return false
	}
	if st.WorkspaceLastCheckAt[server] != "" {
		return true
	}
	for _, a := range st.Attempts {
		if a.Workspace == server {
			return true
		}
	}
	for _, w := range st.Watches {
		if w.Workspace == server {
			return true
		}
	}
	return false
}
