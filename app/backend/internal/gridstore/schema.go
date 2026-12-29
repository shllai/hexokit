package gridstore

import "time"

// SchemaVersion1 is the current plain-file JSON schema version.
const SchemaVersion1 = 1

// HostDoc is the durable host index stored at <state>/grid/host.json.
type HostDoc struct {
	SchemaVersion  int                         `json:"schema_version"`
	Rev            int64                       `json:"rev"`
	UpdatedAt      time.Time                   `json:"updated_at"`
	WorkspaceOrder []string                    `json:"workspace_order"`
	Workspaces     map[string]WorkspaceSummary `json:"workspaces"`
}

// WorkspaceSummary is the host-level index entry for one workspace.
type WorkspaceSummary struct {
	ID    string `json:"id"`
	Slug  string `json:"slug"`
	Name  string `json:"name"`
	MuxID string `json:"mux_id"`
}

// WorkspaceDoc is the durable single-file workspace store at
// <state>/grid/workspaces/<ws_id>.json.
type WorkspaceDoc struct {
	SchemaVersion int                 `json:"schema_version"`
	Rev           int64               `json:"rev"`
	UpdatedAt     time.Time           `json:"updated_at"`
	ID            string              `json:"id"`
	Slug          string              `json:"slug"`
	Name          string              `json:"name"`
	MuxID         string              `json:"mux_id"`
	DefaultCwd    string              `json:"default_cwd,omitempty"`
	AgentPreset   string              `json:"agent_preset,omitempty"`
	OperatorRoot  string              `json:"operator_root,omitempty"`
	PlanProject   string              `json:"plan_project,omitempty"`
	Ephemeral     bool                `json:"ephemeral,omitempty"`
	Protected     bool                `json:"protected,omitempty"`
	TagStyles     map[string]TagStyle `json:"tag_styles,omitempty"`
	TabOrder      []string            `json:"tab_order"`
	Tabs          map[string]Tab      `json:"tabs"`
	Surfaces      map[string]Surface  `json:"surfaces"`
	Resources     map[string]Resource `json:"resources"`
}

// TagStyle configures optional visual metadata for a tab tag in a workspace.
type TagStyle struct {
	Color string `json:"color,omitempty"`
	Flair string `json:"flair,omitempty"`
}

// TabNote is a user or operator note attached to a tab.
type TabNote struct {
	Text string `json:"text"`
	At   int64  `json:"at"`
}

// Tab represents an ordered workspace tab with an optional split/stack layout tree.
type Tab struct {
	ID                string      `json:"id"`
	Title             string      `json:"title"`
	Tags              []string    `json:"tags,omitempty"`
	Color             string      `json:"color,omitempty"`
	Marker            string      `json:"marker,omitempty"`
	Flair             string      `json:"flair,omitempty"`
	Note              *TabNote    `json:"note,omitempty"`
	Role              string      `json:"role,omitempty"`
	Owner             string      `json:"owner,omitempty"`
	OriginGroup       string      `json:"origin_group,omitempty"`
	AgentPreset       string      `json:"agent_preset,omitempty"`
	PlanIssue         string      `json:"plan_issue,omitempty"`
	OperatorRun       string      `json:"operator_run,omitempty"`
	OperatorWorkspace string      `json:"operator_workspace,omitempty"`
	LegacyWindowID    string      `json:"legacy_window_id,omitempty"`
	FocusedStackID    string      `json:"focused_stack_id,omitempty"`
	Layout            *LayoutNode `json:"layout"`
}

// LayoutNode is a tagged union node in a tab's layout tree ("split" or "stack").
type LayoutNode struct {
	Type LayoutNodeType `json:"type"`

	// Split fields (when Type == LayoutSplit)
	Dir      SplitDir      `json:"dir,omitempty"`
	Weights  []float64     `json:"weights,omitempty"`
	Children []*LayoutNode `json:"children,omitempty"`

	// Stack fields (when Type == LayoutStack)
	ID              string   `json:"id,omitempty"`
	ActiveSurfaceID string   `json:"active_surface_id,omitempty"`
	SurfaceIDs      []string `json:"surface_ids,omitempty"`
}

// Surface is a typed view placement bound 1:1 to a Resource.
type Surface struct {
	ID         string      `json:"id"`
	Kind       SurfaceKind `json:"kind"`
	ResourceID string      `json:"resource_id"`
	Title      string      `json:"title,omitempty"`
	PlanIssue  string      `json:"plan_issue,omitempty"`
}

// Resource is a durable backing target (terminal PTY, webview, VS Code, or GUI).
type Resource struct {
	ID       string            `json:"id"`
	Kind     SurfaceKind       `json:"kind"`
	Terminal *TerminalResource `json:"terminal,omitempty"`
	Webview  *WebviewResource  `json:"webview,omitempty"`
	VSCode   *VSCodeResource   `json:"vscode,omitempty"`
	GUI      *GuiResource      `json:"gui,omitempty"`
}

// TerminalSpawnSpec captures the argv/cwd/env/size used to spawn or recreate a terminal.
type TerminalSpawnSpec struct {
	Cwd  string            `json:"cwd,omitempty"`
	Argv []string          `json:"argv,omitempty"`
	Env  map[string]string `json:"env,omitempty"`
	Cols uint16            `json:"cols,omitempty"`
	Rows uint16            `json:"rows,omitempty"`
}

// TerminalResource binds a Surface to a hexomuxd terminal instance.
type TerminalResource struct {
	MuxID           string             `json:"mux_id"`
	TerminalID      uint64             `json:"terminal_id"`
	LastIncarnation uint64             `json:"last_incarnation"`
	Spawn           *TerminalSpawnSpec `json:"spawn,omitempty"`
	LegacyPaneID    string             `json:"legacy_pane_id,omitempty"`
}

// WebviewResource describes a webview surface target.
type WebviewResource struct {
	URL         string `json:"url"`
	PresentRoot string `json:"present_root,omitempty"`
}

// VSCodeResource describes a VS Code folder or workspace target.
type VSCodeResource struct {
	Folder        string `json:"folder,omitempty"`
	WorkspaceFile string `json:"workspace_file,omitempty"`
}

// GuiResource describes a host GUI window/application target.
type GuiResource struct {
	Target   string `json:"target,omitempty"`
	App      string `json:"app,omitempty"`
	WindowID string `json:"window_id,omitempty"`
	URL      string `json:"url,omitempty"`
}
