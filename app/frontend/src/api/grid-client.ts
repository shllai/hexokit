import type {
  CloseMode,
  ClosedEntry,
  GuiResource,
  HostDoc,
  LayoutAction,
  ReconciledHost,
  ReconciledTerminal,
  ReconciledWorkspace,
  ResolvedTarget,
  SplitDir,
  Surface,
  SurfaceKind,
  Tab,
  TabNote,
  TagStyle,
  TerminalSpawnSpec,
  VSCodeResource,
  WebviewResource,
  WorkspaceDoc,
} from "@/types/grid";

export type GridErrorCode =
  | "rev_conflict"
  | "idempotency_conflict"
  | "store_corrupt"
  | "not_found"
  | "protected"
  | "duplicate_slug"
  | "invalid_request";

export class GridApiError extends Error {
  constructor(
    message: string,
    public readonly status: number,
    public readonly code?: string,
    public readonly currentRev?: number,
    public readonly workspace?: WorkspaceDoc,
    public readonly host?: HostDoc,
    public readonly path?: string,
  ) {
    super(message);
    this.name = "GridApiError";
  }
}

export function newGridOpId(): string {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    return crypto.randomUUID();
  }
  return `op-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`;
}

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

async function parseErrorAndThrow(res: Response): Promise<never> {
  const raw: unknown = await res.json().catch(() => null);
  let message = `Grid request failed (${res.status})`;
  let code: string | undefined;
  let currentRev: number | undefined;
  let workspace: WorkspaceDoc | undefined;
  let host: HostDoc | undefined;
  let path: string | undefined;

  if (isObject(raw)) {
    if (typeof raw.error === "string" && raw.error.length > 0) message = raw.error;
    if (typeof raw.code === "string") code = raw.code;
    if (typeof raw.current_rev === "number") currentRev = raw.current_rev;
    if (isObject(raw.workspace) && typeof raw.workspace.id === "string") {
      workspace = raw.workspace as unknown as WorkspaceDoc;
    }
    if (isObject(raw.host) && Array.isArray(raw.host.workspace_order)) {
      host = raw.host as unknown as HostDoc;
    }
    if (typeof raw.path === "string") path = raw.path;
  }

  throw new GridApiError(message, res.status, code, currentRev, workspace, host, path);
}

async function gridGet<T>(url: string): Promise<T> {
  const res = await fetch(url, { method: "GET" });
  if (!res.ok) await parseErrorAndThrow(res);
  return res.json() as Promise<T>;
}

async function gridPost<T, B extends { op_id?: string }>(url: string, body: B): Promise<T> {
  const payload = body.op_id ? body : { ...body, op_id: newGridOpId() };
  const res = await fetch(url, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload),
  });
  if (!res.ok) await parseErrorAndThrow(res);
  return res.json() as Promise<T>;
}

export interface SurfaceSpecInput {
  kind: SurfaceKind;
  title?: string;
  terminal?: TerminalSpawnSpec;
  webview?: WebviewResource;
  vscode?: VSCodeResource;
  gui?: GuiResource;
}

export interface CreateWorkspaceRequest {
  expected_rev: number;
  op_id?: string;
  slug: string;
  name: string;
  default_cwd?: string;
  agent_preset?: string;
  operator_root?: string;
  plan_project?: string;
  ephemeral?: boolean;
  protected?: boolean;
  tag_styles?: Record<string, TagStyle>;
}

export interface ReorderWorkspacesRequest {
  expected_rev: number;
  op_id?: string;
  workspace_order: string[];
}

export interface UpdateWorkspaceRequest {
  expected_rev: number;
  op_id?: string;
  slug?: string;
  name?: string;
  default_cwd?: string;
  agent_preset?: string;
  operator_root?: string;
  plan_project?: string;
  ephemeral?: boolean;
  protected?: boolean;
  tag_styles?: Record<string, TagStyle>;
}

export interface DeleteWorkspaceRequest {
  expected_rev: number;
  op_id?: string;
  force?: boolean;
}

export interface CreateTabRequest {
  expected_rev: number;
  op_id?: string;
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
  index?: number;
  insert_at_start?: boolean;
  surface?: SurfaceSpecInput;
}

export interface ReorderTabsRequest {
  expected_rev: number;
  op_id?: string;
  tab_order: string[];
}

export interface UpdateTabRequest {
  expected_rev: number;
  op_id?: string;
  title?: string;
  tags?: string[];
  clear_tags?: boolean;
  color?: string;
  marker?: string;
  flair?: string;
  note?: TabNote;
  clear_note?: boolean;
  role?: string;
  owner?: string;
  origin_group?: string;
  agent_preset?: string;
  plan_issue?: string;
}

export interface CloseRequest {
  expected_rev: number;
  op_id?: string;
  mode?: CloseMode;
}

export interface AddSurfaceRequest {
  expected_rev: number;
  op_id?: string;
  tab_id: string;
  target_stack_id?: string;
  index?: number;
  split_dir?: SplitDir;
  split_after?: boolean;
  split_ratio?: number;
  surface: SurfaceSpecInput;
}

export interface MoveSurfaceRequest {
  expected_rev: number;
  op_id?: string;
  surface_id: string;
  target_tab_id: string;
  target_stack_id?: string;
  index?: number;
  split_dir?: SplitDir;
  split_after?: boolean;
  split_ratio?: number;
  split_root?: boolean;
}

export interface UpdateSurfaceRequest {
  expected_rev: number;
  op_id?: string;
  title?: string;
  webview_url?: string;
  vscode_folder?: string;
  vscode_workspace_file?: string;
}

export interface UpdateLayoutRequest {
  expected_rev: number;
  op_id?: string;
  tab_id: string;
  action: LayoutAction;
  stack_id?: string;
  surface_id?: string;
  surface_ids?: string[];
  path?: number[];
  weights?: number[];
}

export interface RespawnResourceRequest {
  expected_rev: number;
  op_id?: string;
  cwd?: string;
  argv?: string[];
}

export interface AttachResourceRequest {
  expected_rev: number;
  op_id?: string;
  tab_id: string;
  target_stack_id?: string;
  index?: number;
  split_dir?: SplitDir;
  split_after?: boolean;
  split_ratio?: number;
  title?: string;
  mux_id?: string;
  terminal_id?: number;
  incarnation?: number;
}

export interface ReopenClosedRequest {
  expected_rev: number;
  op_id?: string;
  target_tab_id?: string;
}

export interface ResolveGridTargetParams {
  ref?: string;
  workspace?: string;
  tab?: string;
  fragment?: string;
}

export interface ImportTmuxRequest {
  server: string;
  slug?: string;
  name?: string;
}

export interface ImportTmuxResponse {
  workspace: WorkspaceDoc;
  host: HostDoc;
}

export function fetchGridHost(): Promise<ReconciledHost> {
  return gridGet<ReconciledHost>("/api/grid/host");
}

export function fetchGridWorkspace(wsIdOrSlug: string): Promise<ReconciledWorkspace> {
  return gridGet<ReconciledWorkspace>(`/api/grid/workspaces/${encodeURIComponent(wsIdOrSlug)}`);
}

export function createGridWorkspace(req: CreateWorkspaceRequest): Promise<{
  host: HostDoc;
  workspace: WorkspaceDoc;
  idempotent_replay: boolean;
}> {
  return gridPost("/api/grid/workspaces", req);
}

export function reorderGridWorkspaces(req: ReorderWorkspacesRequest): Promise<{
  host: HostDoc;
  idempotent_replay: boolean;
}> {
  return gridPost("/api/grid/workspaces/order", req);
}

export function updateGridWorkspace(
  wsIdOrSlug: string,
  req: UpdateWorkspaceRequest,
): Promise<{
  workspace: WorkspaceDoc;
  idempotent_replay: boolean;
}> {
  return gridPost(`/api/grid/workspaces/${encodeURIComponent(wsIdOrSlug)}/update`, req);
}

export function deleteGridWorkspace(
  wsIdOrSlug: string,
  req: DeleteWorkspaceRequest,
): Promise<{
  host: HostDoc;
  idempotent_replay: boolean;
}> {
  return gridPost(`/api/grid/workspaces/${encodeURIComponent(wsIdOrSlug)}/delete`, req);
}

export function createGridTab(
  wsIdOrSlug: string,
  req: CreateTabRequest,
): Promise<{
  workspace: WorkspaceDoc;
  tab: Tab;
  idempotent_replay: boolean;
}> {
  return gridPost(`/api/grid/workspaces/${encodeURIComponent(wsIdOrSlug)}/tabs`, req);
}

export function reorderGridTabs(
  wsIdOrSlug: string,
  req: ReorderTabsRequest,
): Promise<{
  workspace: WorkspaceDoc;
  idempotent_replay: boolean;
}> {
  return gridPost(`/api/grid/workspaces/${encodeURIComponent(wsIdOrSlug)}/tabs/order`, req);
}

export function updateGridTab(
  wsIdOrSlug: string,
  tabId: string,
  req: UpdateTabRequest,
): Promise<{
  workspace: WorkspaceDoc;
  idempotent_replay: boolean;
}> {
  return gridPost(
    `/api/grid/workspaces/${encodeURIComponent(wsIdOrSlug)}/tabs/${encodeURIComponent(tabId)}/update`,
    req,
  );
}

export function closeGridTab(
  wsIdOrSlug: string,
  tabId: string,
  req: CloseRequest,
): Promise<{
  workspace: WorkspaceDoc;
  idempotent_replay: boolean;
}> {
  return gridPost(
    `/api/grid/workspaces/${encodeURIComponent(wsIdOrSlug)}/tabs/${encodeURIComponent(tabId)}/close`,
    req,
  );
}

export function addGridSurface(
  wsIdOrSlug: string,
  req: AddSurfaceRequest,
): Promise<{
  workspace: WorkspaceDoc;
  surface: Surface;
  idempotent_replay: boolean;
}> {
  return gridPost(`/api/grid/workspaces/${encodeURIComponent(wsIdOrSlug)}/surfaces/add`, req);
}

export function moveGridSurface(
  wsIdOrSlug: string,
  req: MoveSurfaceRequest,
): Promise<{
  workspace: WorkspaceDoc;
  idempotent_replay: boolean;
}> {
  return gridPost(`/api/grid/workspaces/${encodeURIComponent(wsIdOrSlug)}/surfaces/move`, req);
}

export function updateGridSurface(
  wsIdOrSlug: string,
  surfaceId: string,
  req: UpdateSurfaceRequest,
): Promise<{
  workspace: WorkspaceDoc;
  idempotent_replay: boolean;
}> {
  return gridPost(
    `/api/grid/workspaces/${encodeURIComponent(wsIdOrSlug)}/surfaces/${encodeURIComponent(surfaceId)}/update`,
    req,
  );
}

export function closeGridSurface(
  wsIdOrSlug: string,
  surfaceId: string,
  req: CloseRequest,
): Promise<{
  workspace: WorkspaceDoc;
  idempotent_replay: boolean;
}> {
  return gridPost(
    `/api/grid/workspaces/${encodeURIComponent(wsIdOrSlug)}/surfaces/${encodeURIComponent(surfaceId)}/close`,
    req,
  );
}

export function updateGridLayout(
  wsIdOrSlug: string,
  req: UpdateLayoutRequest,
): Promise<{
  workspace: WorkspaceDoc;
  idempotent_replay: boolean;
}> {
  return gridPost(`/api/grid/workspaces/${encodeURIComponent(wsIdOrSlug)}/layout`, req);
}

export function respawnGridResource(
  wsIdOrSlug: string,
  resId: string,
  req: RespawnResourceRequest,
): Promise<{
  workspace: WorkspaceDoc;
  terminal: ReconciledTerminal;
  idempotent_replay: boolean;
}> {
  return gridPost(
    `/api/grid/workspaces/${encodeURIComponent(wsIdOrSlug)}/resources/${encodeURIComponent(resId)}/respawn`,
    req,
  );
}

export function attachGridResource(
  wsIdOrSlug: string,
  resId: string,
  req: AttachResourceRequest,
): Promise<{
  workspace: WorkspaceDoc;
  surface: Surface;
  idempotent_replay: boolean;
}> {
  return gridPost(
    `/api/grid/workspaces/${encodeURIComponent(wsIdOrSlug)}/resources/${encodeURIComponent(resId)}/attach`,
    req,
  );
}

export async function fetchGridClosed(wsIdOrSlug: string): Promise<ClosedEntry[]> {
  const res = await gridGet<{ entries?: ClosedEntry[] }>(
    `/api/grid/workspaces/${encodeURIComponent(wsIdOrSlug)}/closed`,
  );
  return res.entries ?? [];
}

export function reopenGridClosed(
  wsIdOrSlug: string,
  closedId: string,
  req: ReopenClosedRequest,
): Promise<{
  workspace: WorkspaceDoc;
  idempotent_replay: boolean;
}> {
  return gridPost(
    `/api/grid/workspaces/${encodeURIComponent(wsIdOrSlug)}/closed/${encodeURIComponent(closedId)}/reopen`,
    req,
  );
}

export function resolveGridTarget(params: ResolveGridTargetParams): Promise<ResolvedTarget> {
  const q = new URLSearchParams();
  if (params.ref) q.set("ref", params.ref);
  if (params.workspace) q.set("workspace", params.workspace);
  if (params.tab) q.set("tab", params.tab);
  if (params.fragment) q.set("fragment", params.fragment);
  return gridGet<ResolvedTarget>(`/api/grid/resolve?${q.toString()}`);
}

export async function importTmuxToGrid(req: ImportTmuxRequest): Promise<ImportTmuxResponse> {
  const res = await fetch("/api/grid/import-tmux", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(req),
  });
  if (!res.ok) await parseErrorAndThrow(res);
  return res.json() as Promise<ImportTmuxResponse>;
}
