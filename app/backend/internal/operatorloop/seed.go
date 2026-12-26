package operatorloop

import (
	"context"
	"os"

	"hexokit/internal/operator"
)

// StateFileExists reports whether state.yaml exists and holds any Attempt,
// Watch, or WorkspaceLastCheckAt entry for server — the switch
// cron.Deps.LoopSeed uses to seed the loop entry without spuriously seeding
// unrelated workspaces.
func StateFileExists(ctx context.Context, server string) bool {
	ws := operator.ServerLabel(server)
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
	if st.WorkspaceLastCheckAt[ws] != "" {
		return true
	}
	for _, a := range st.Attempts {
		if a.Workspace == ws {
			return true
		}
	}
	for _, w := range st.Watches {
		if w.Workspace == ws {
			return true
		}
	}
	return false
}
