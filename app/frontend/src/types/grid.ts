export type SurfaceKind = "terminal" | "webview" | "vscode" | "gui";

export type SplitDir = "h" | "v";

export type TerminalLiveState =
  | "live"
  | "exited"
  | "restorable"
  | "missing"
  | "daemon_unavailable"
  | "unattached";

export type SurfaceLiveState =
  | "loading"
  | "ready"
  | "unreachable"
  | "blocked"
  | "code_server_unavailable"
  | "gui_unavailable";

export type CloseMode = "detach" | "terminate";

export type StoreHealth = "ok" | "corrupt";

export type LayoutAction =
  | "focus_stack"
  | "select_surface"
  | "reorder_stack"
  | "set_split_weights";

export type ClosedKind = "tab" | "surface";

export interface LayoutSplitNode {
  type: "split";
  dir: SplitDir;
  weights: number[];
  children: LayoutNode[];
}

export interface LayoutStackNode {
  type: "stack";
  id: string;
  active_surface_id: string;
  surface_ids: string[];
}

export type LayoutNode = LayoutSplitNode | LayoutStackNode;

export interface WorkspaceSummary {
  id: string;
  slug: string;
  name: string;
  mux_id: string;
}

export interface HostDoc {
  schema_version: number;
  rev: number;
  updated_at: string;
  workspace_order: string[];
  workspaces: Record<string, WorkspaceSummary>;
}

export interface TagStyle {
  color?: string;
  flair?: string;
}

export interface TabNote {
  text: string;
  at: number;
}

export interface Tab {
  id: string;
  title: string;
  tags?: string[];
  color?: string;
  marker?: string;
  flair?: string;
  note?: TabNote;
  role?: string;
  owner?: string;
  origin_group?: string;
  agent_preset?: string;
  plan_issue?: string;
  operator_run?: string;
  operator_workspace?: string;
  legacy_window_id?: string;
  focused_stack_id?: string;
  layout: LayoutNode | null;
}

export interface Surface {
  id: string;
  kind: SurfaceKind;
  resource_id: string;
  title?: string;
}

export interface TerminalSpawnSpec {
  cwd?: string;
  argv?: string[];
  env?: Record<string, string>;
  cols?: number;
  rows?: number;
}

export interface TerminalResource {
  mux_id: string;
  terminal_id: number;
  last_incarnation: number;
  spawn?: TerminalSpawnSpec;
  legacy_pane_id?: string;
}

export interface WebviewResource {
  url: string;
  present_root?: string;
}

export interface VSCodeResource {
  folder?: string;
  workspace_file?: string;
}

export interface GuiResource {
  target?: string;
  app?: string;
  window_id?: string;
  url?: string;
}

export interface Resource {
  id: string;
  kind: SurfaceKind;
  terminal?: TerminalResource;
  webview?: WebviewResource;
  vscode?: VSCodeResource;
  gui?: GuiResource;
}

export interface WorkspaceDoc {
  schema_version: number;
  rev: number;
  updated_at: string;
  id: string;
  slug: string;
  name: string;
  mux_id: string;
  default_cwd?: string;
  agent_preset?: string;
  operator_root?: string;
  plan_project?: string;
  ephemeral?: boolean;
  protected?: boolean;
  tag_styles?: Record<string, TagStyle>;
  tab_order: string[];
  tabs: Record<string, Tab>;
  surfaces: Record<string, Surface>;
  resources: Record<string, Resource>;
}

export interface ViewerSummary {
  client_id: string;
  mux_id: string;
  terminal_id: number;
  incarnation: number;
  is_owner: boolean;
  priority: string;
  device?: string;
  peer?: string;
  connected_at: string;
  last_active_at: string;
}

export interface DaemonHealth {
  mux_id: string;
  reachable: boolean;
  error?: string;
}

export interface ReconciledHostWorkspace {
  id: string;
  slug: string;
  name: string;
  mux_id: string;
  default_cwd?: string;
  ephemeral?: boolean;
  protected?: boolean;
  store_state: StoreHealth;
  error?: string;
  path?: string;
  rev?: number;
  tab_count: number;
  mux_running: boolean;
}

export interface ReconciledHost {
  store_state: StoreHealth;
  error?: string;
  path?: string;
  host: HostDoc;
  workspaces: ReconciledHostWorkspace[];
}

export interface AgentStateSidecar {
  mux_id: string;
  terminal_id: number;
  incarnation?: number;
  pid?: number;
  state?: string;
  state_at?: number;
  agent_session?: string;
  agent_result?: string;
  agent_turn?: string;
  context_usage?: string;
  step_start?: string;
  updated_at?: number;
}

export interface ReconciledTerminal {
  mux_id: string;
  terminal_id: number;
  incarnation: number;
  state: TerminalLiveState;
  cols?: number;
  rows?: number;
  title?: string;
  exit_code?: number;
  signal?: number;
  cwd?: string;
  argv?: string[];
  shell_pid?: number;
  foreground_pid?: number;
  foreground_comm?: string;
  labels?: Record<string, string>;
  owner_connected?: boolean;
  subscriber_count?: number;
  viewers?: ViewerSummary[];
  agent?: AgentStateSidecar;
  manifest_cwd?: string;
  manifest_argv?: string[];
}

export interface ReconciledSurface extends Surface {
  state?: SurfaceLiveState;
  reason?: string;
  terminal?: ReconciledTerminal;
}

export interface ReconciledResource extends Omit<Resource, "terminal"> {
  terminal?: ReconciledTerminal;
  surface_state?: SurfaceLiveState;
}

export interface ReconciledWorkspace {
  store_state: StoreHealth;
  error?: string;
  path?: string;
  workspace?: WorkspaceDoc;
  surfaces?: Record<string, ReconciledSurface>;
  unattached_terminals?: ReconciledTerminal[];
  detached_resources?: ReconciledResource[];
  daemons?: Record<string, DaemonHealth>;
}

export interface ClosedEntry {
  id: string;
  closed_at: string;
  workspace_id: string;
  kind: ClosedKind;
  tab_id?: string;
  tab?: Tab;
  surfaces?: Surface[];
  resources?: Resource[];
}

export interface ResolvedTarget {
  workspace_id: string;
  workspace_slug: string;
  mux_id: string;
  tab_id: string;
  surface_id?: string;
  resource_id?: string;
  canonical_path: string;
  canonical_url?: string;
}
