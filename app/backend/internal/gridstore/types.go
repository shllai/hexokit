package gridstore

import (
	"errors"
	"fmt"
)

// ErrInvalidEnum indicates a closed-set string failed parsing.
var ErrInvalidEnum = errors.New("gridstore: invalid enum value")

// SurfaceKind identifies the surface/resource variant.
type SurfaceKind string

const (
	SurfaceTerminal SurfaceKind = "terminal"
	SurfaceWebview  SurfaceKind = "webview"
	SurfaceVSCode   SurfaceKind = "vscode"
	SurfaceGUI      SurfaceKind = "gui"
)

// String returns the canonical wire string.
func (k SurfaceKind) String() string {
	//exhaustive:enforce
	switch k {
	case SurfaceTerminal:
		return "terminal"
	case SurfaceWebview:
		return "webview"
	case SurfaceVSCode:
		return "vscode"
	case SurfaceGUI:
		return "gui"
	}
	return string(k)
}

// ParseSurfaceKind parses a canonical SurfaceKind string.
func ParseSurfaceKind(s string) (SurfaceKind, error) {
	switch s {
	case string(SurfaceTerminal):
		return SurfaceTerminal, nil
	case string(SurfaceWebview):
		return SurfaceWebview, nil
	case string(SurfaceVSCode):
		return SurfaceVSCode, nil
	case string(SurfaceGUI):
		return SurfaceGUI, nil
	default:
		return "", fmt.Errorf("%w: unknown surface kind %q", ErrInvalidEnum, s)
	}
}

// LayoutNodeType identifies the node variant in a tab layout tree.
type LayoutNodeType string

const (
	LayoutSplit LayoutNodeType = "split"
	LayoutStack LayoutNodeType = "stack"
)

// String returns the canonical wire string.
func (t LayoutNodeType) String() string {
	//exhaustive:enforce
	switch t {
	case LayoutSplit:
		return "split"
	case LayoutStack:
		return "stack"
	}
	return string(t)
}

// ParseLayoutNodeType parses a canonical LayoutNodeType string.
func ParseLayoutNodeType(s string) (LayoutNodeType, error) {
	switch s {
	case string(LayoutSplit):
		return LayoutSplit, nil
	case string(LayoutStack):
		return LayoutStack, nil
	default:
		return "", fmt.Errorf("%w: unknown layout node type %q", ErrInvalidEnum, s)
	}
}

// SplitDir identifies the split orientation.
type SplitDir string

const (
	SplitHorizontal SplitDir = "h"
	SplitVertical   SplitDir = "v"
)

// String returns the canonical wire string.
func (d SplitDir) String() string {
	//exhaustive:enforce
	switch d {
	case SplitHorizontal:
		return "h"
	case SplitVertical:
		return "v"
	}
	return string(d)
}

// ParseSplitDir parses a canonical SplitDir string.
func ParseSplitDir(s string) (SplitDir, error) {
	switch s {
	case string(SplitHorizontal):
		return SplitHorizontal, nil
	case string(SplitVertical):
		return SplitVertical, nil
	default:
		return "", fmt.Errorf("%w: unknown split dir %q", ErrInvalidEnum, s)
	}
}

// TerminalLiveState represents the reconciled runtime state of a terminal resource.
type TerminalLiveState string

const (
	TerminalLive              TerminalLiveState = "live"
	TerminalExited            TerminalLiveState = "exited"
	TerminalRestorable        TerminalLiveState = "restorable"
	TerminalMissing           TerminalLiveState = "missing"
	TerminalDaemonUnavailable TerminalLiveState = "daemon_unavailable"
	TerminalUnattached        TerminalLiveState = "unattached"
)

// String returns the canonical wire string.
func (s TerminalLiveState) String() string {
	//exhaustive:enforce
	switch s {
	case TerminalLive:
		return "live"
	case TerminalExited:
		return "exited"
	case TerminalRestorable:
		return "restorable"
	case TerminalMissing:
		return "missing"
	case TerminalDaemonUnavailable:
		return "daemon_unavailable"
	case TerminalUnattached:
		return "unattached"
	}
	return string(s)
}

// ParseTerminalLiveState parses a canonical TerminalLiveState string.
func ParseTerminalLiveState(s string) (TerminalLiveState, error) {
	switch s {
	case string(TerminalLive):
		return TerminalLive, nil
	case string(TerminalExited):
		return TerminalExited, nil
	case string(TerminalRestorable):
		return TerminalRestorable, nil
	case string(TerminalMissing):
		return TerminalMissing, nil
	case string(TerminalDaemonUnavailable):
		return TerminalDaemonUnavailable, nil
	case string(TerminalUnattached):
		return TerminalUnattached, nil
	default:
		return "", fmt.Errorf("%w: unknown terminal live state %q", ErrInvalidEnum, s)
	}
}

// SurfaceLiveState represents the reconciled runtime state of a non-terminal surface.
type SurfaceLiveState string

const (
	SurfaceLoading               SurfaceLiveState = "loading"
	SurfaceReady                 SurfaceLiveState = "ready"
	SurfaceUnreachable           SurfaceLiveState = "unreachable"
	SurfaceBlocked               SurfaceLiveState = "blocked"
	SurfaceCodeServerUnavailable SurfaceLiveState = "code_server_unavailable"
	SurfaceGUIUnavailable        SurfaceLiveState = "gui_unavailable"
)

// String returns the canonical wire string.
func (s SurfaceLiveState) String() string {
	//exhaustive:enforce
	switch s {
	case SurfaceLoading:
		return "loading"
	case SurfaceReady:
		return "ready"
	case SurfaceUnreachable:
		return "unreachable"
	case SurfaceBlocked:
		return "blocked"
	case SurfaceCodeServerUnavailable:
		return "code_server_unavailable"
	case SurfaceGUIUnavailable:
		return "gui_unavailable"
	}
	return string(s)
}

// ParseSurfaceLiveState parses a canonical SurfaceLiveState string.
func ParseSurfaceLiveState(s string) (SurfaceLiveState, error) {
	switch s {
	case string(SurfaceLoading):
		return SurfaceLoading, nil
	case string(SurfaceReady):
		return SurfaceReady, nil
	case string(SurfaceUnreachable):
		return SurfaceUnreachable, nil
	case string(SurfaceBlocked):
		return SurfaceBlocked, nil
	case string(SurfaceCodeServerUnavailable):
		return SurfaceCodeServerUnavailable, nil
	case string(SurfaceGUIUnavailable):
		return SurfaceGUIUnavailable, nil
	default:
		return "", fmt.Errorf("%w: unknown surface live state %q", ErrInvalidEnum, s)
	}
}

// CloseMode selects view-detach vs resource-terminate semantics.
type CloseMode string

const (
	CloseDetach    CloseMode = "detach"
	CloseTerminate CloseMode = "terminate"
)

// String returns the canonical wire string.
func (m CloseMode) String() string {
	//exhaustive:enforce
	switch m {
	case CloseDetach:
		return "detach"
	case CloseTerminate:
		return "terminate"
	}
	return string(m)
}

// ParseCloseMode parses a canonical CloseMode string.
func ParseCloseMode(s string) (CloseMode, error) {
	switch s {
	case string(CloseDetach):
		return CloseDetach, nil
	case string(CloseTerminate):
		return CloseTerminate, nil
	default:
		return "", fmt.Errorf("%w: unknown close mode %q", ErrInvalidEnum, s)
	}
}

// StoreHealth reports whether a plain-file store document decoded cleanly.
type StoreHealth string

const (
	StoreOK      StoreHealth = "ok"
	StoreCorrupt StoreHealth = "corrupt"
)

// String returns the canonical wire string.
func (h StoreHealth) String() string {
	//exhaustive:enforce
	switch h {
	case StoreOK:
		return "ok"
	case StoreCorrupt:
		return "corrupt"
	}
	return string(h)
}

// ParseStoreHealth parses a canonical StoreHealth string.
func ParseStoreHealth(s string) (StoreHealth, error) {
	switch s {
	case string(StoreOK):
		return StoreOK, nil
	case string(StoreCorrupt):
		return StoreCorrupt, nil
	default:
		return "", fmt.Errorf("%w: unknown store health %q", ErrInvalidEnum, s)
	}
}

// LayoutAction identifies a mutation action on POST /api/grid/workspaces/{wsId}/layout.
type LayoutAction string

const (
	LayoutActionFocusStack      LayoutAction = "focus_stack"
	LayoutActionSelectSurface   LayoutAction = "select_surface"
	LayoutActionReorderStack    LayoutAction = "reorder_stack"
	LayoutActionSetSplitWeights LayoutAction = "set_split_weights"
)

// String returns the canonical wire string.
func (a LayoutAction) String() string {
	//exhaustive:enforce
	switch a {
	case LayoutActionFocusStack:
		return "focus_stack"
	case LayoutActionSelectSurface:
		return "select_surface"
	case LayoutActionReorderStack:
		return "reorder_stack"
	case LayoutActionSetSplitWeights:
		return "set_split_weights"
	}
	return string(a)
}

// ParseLayoutAction parses a canonical LayoutAction string.
func ParseLayoutAction(s string) (LayoutAction, error) {
	switch s {
	case string(LayoutActionFocusStack):
		return LayoutActionFocusStack, nil
	case string(LayoutActionSelectSurface):
		return LayoutActionSelectSurface, nil
	case string(LayoutActionReorderStack):
		return LayoutActionReorderStack, nil
	case string(LayoutActionSetSplitWeights):
		return LayoutActionSetSplitWeights, nil
	default:
		return "", fmt.Errorf("%w: unknown layout action %q", ErrInvalidEnum, s)
	}
}

// ClosedKind identifies the subject kind of a ClosedEntry in grid/closed/<ws_id>/.
type ClosedKind string

const (
	ClosedTab     ClosedKind = "tab"
	ClosedSurface ClosedKind = "surface"
)

// String returns the canonical wire string.
func (k ClosedKind) String() string {
	//exhaustive:enforce
	switch k {
	case ClosedTab:
		return "tab"
	case ClosedSurface:
		return "surface"
	}
	return string(k)
}

// ParseClosedKind parses a canonical ClosedKind string.
func ParseClosedKind(s string) (ClosedKind, error) {
	switch s {
	case string(ClosedTab):
		return ClosedTab, nil
	case string(ClosedSurface):
		return ClosedSurface, nil
	default:
		return "", fmt.Errorf("%w: unknown closed kind %q", ErrInvalidEnum, s)
	}
}
