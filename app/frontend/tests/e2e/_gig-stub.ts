import type { Page, Route } from "@playwright/test";
import type {
  GigCliModels,
  GigCliStatusRow,
  GigMcpCliRow,
  GigMcpStatusRow,
  GigQuotaRow,
} from "@/api/client";

// Browser-level `/api/gig/*` stub shared by the Agents-tab and agent-preset
// e2e specs and demos. gig owns agent presets, roles, CLIs and models; the SPA
// reaches them only through the daemon's `/api/gig/*` routes, so stubbing those
// at `page.route` guarantees no run can ever read or write a real
// `~/.config/gig/`. The stub is stateful and applies gig's own semantics: a put
// replaces the whole preset, shipped presets refuse put/rename/delete, a put
// naming an effort the CLI does not offer is refused with gig's message.
// Seeded unknown roles are returned by show but omitted from applies and
// options. Put, Duplicate and Rename refuse to save an unknown role.
// A put that omits the stale key can repair the preset.
// Rename and Delete move or clear the machine default like gig does, and
// `applies` is the flattened `extends` chain over the CLI definitions' role
// entries (what `gig who <role> --preset <name>` reports). Every write is
// recorded on `ops`; the window preset route is stubbed too and recorded on
// `windowPosts`. `installed: false` models a host without gig: the list is
// `{installed:false}` and every other route fails with a 503.

export type StubRoleSetting = { cli?: string; model?: string; effort?: string };
export type StubGigPreset = {
  description?: string;
  extends?: string;
  roles?: Record<string, StubRoleSetting>;
};

/** One write the stub saw: the path under `/api/gig/` and its JSON body. */
export type GigOp = { path: string; body: Record<string, unknown> };
/** One `POST /api/windows/<id>/agent-preset` the stub saw. */
export type WindowPresetPost = { windowId: string; server: string | null; body: { agent_preset: string | null } };

export type GigStub = {
  ops: GigOp[];
  windowPosts: WindowPresetPost[];
  modelsRequests: string[];
  failNextRefresh: (message: string) => void;
  /** The machine default right now ("" when none). */
  machineDefault: () => string;
  /** A user preset's current stored definition, or undefined. */
  userPreset: (name: string) => StubGigPreset | undefined;
  /** Makes the next write (put/duplicate/rename/delete/use) fail like a gig
   *  refusal: HTTP 400 `{error: message, field?}`, nothing changed. */
  refuseNextWrite: (message: string, field?: string) => void;
  /** Makes the next `clis/install` or `clis/upgrade` fail (either HTTP error
   *  when httpStatus is set, or structured HTTP 200 package-manager failure). */
  failNextCliAction: (failure: { error: string; exit_code?: number; httpStatus?: number }) => void;
};

type CliDef = { name: string; can: { run: boolean; effort?: string[]; approval?: string[]; resume: boolean; fork: boolean; export: boolean; import: boolean; native: boolean }; roles: Record<string, { model: string; effort?: string }> };

const OFFERED = {
  claude: ["low", "medium", "high"],
  codex: ["low", "medium", "high", "xhigh"],
};

const CLIS: CliDef[] = [
  {
    name: "claude",
    can: { run: true, effort: OFFERED.claude, approval: ["bypass", "ask", "plan"], resume: true, fork: true, export: true, import: true, native: true },
    roles: {
      session: { model: "opus", effort: "high" },
      worker: { model: "sonnet", effort: "high" },
      review: { model: "opus", effort: "high" },
      fast: { model: "sonnet", effort: "medium" },
    },
  },
  {
    name: "codex",
    can: { run: true, effort: OFFERED.codex, approval: ["bypass", "ask"], resume: false, fork: true, export: true, import: true, native: false },
    roles: {
      session: { model: "gpt-6-astra", effort: "high" },
      worker: { model: "gpt-6-astra", effort: "high" },
      review: { model: "gpt-5.6-sol", effort: "xhigh" },
      fast: { model: "gpt-5.6-luna", effort: "low" },
    },
  },
  {
    name: "agy",
    can: { run: true, approval: ["bypass", "ask", "plan"], resume: false, fork: false, export: true, import: false, native: false },
    roles: {
      session: { model: "gemini-3.1-pro-high" },
      worker: { model: "gemini-3.1-pro-high" },
      review: { model: "gemini-3.1-pro-high" },
      fast: { model: "gemini-3.6-flash-low" },
    },
  },
  {
    name: "kimi",
    can: { run: true, approval: ["bypass", "ask", "plan"], resume: false, fork: false, export: true, import: false, native: false },
    roles: {
      session: { model: "kimi-3.1-pro" },
      worker: { model: "kimi-3.1-pro" },
      review: { model: "kimi-3.1-pro" },
      fast: { model: "kimi-3.1-pro" },
    },
  },
  {
    name: "pi",
    can: { run: true, approval: ["bypass"], resume: true, fork: true, export: true, import: false, native: false },
    roles: {
      session: { model: "gemini-4-neon" },
      worker: { model: "gemini-4-neon" },
      review: { model: "gemini-4-neon" },
      fast: { model: "gemini-4-neon" },
    },
  },
];

const SHIPPED_ROLES = ["session", "worker", "review", "fast"];

/** Shipped presets in gig's order; read-only. */
const SHIPPED: Array<[string, StubGigPreset]> = [
  ["claude", { description: "Session and workers on Claude", roles: { session: { cli: "claude" }, worker: { cli: "claude" } } }],
  ["claude-codex", { description: "Session on Claude; workers on Codex", extends: "claude", roles: { worker: { cli: "codex" } } }],
  ["claude-kimi", { description: "Session on Claude; workers on Kimi", extends: "claude", roles: { worker: { cli: "kimi" } } }],
  ["codex", { description: "Session and workers on Codex", roles: { session: { cli: "codex" }, worker: { cli: "codex" } } }],
];

/** Models as `gig models --json` reports them. kimi lists enough to exceed the
 *  SPA's searchable-list threshold. */
const MODELS: GigCliModels[] = [
  {
    cli: "claude",
    discovery: "claude",
    from: "cache",
    models: [
      { id: "opus", label: "Opus", efforts: OFFERED.claude, default: false, source: "discovered" },
      { id: "sonnet", label: "Sonnet", efforts: OFFERED.claude, default: true, source: "discovered" },
    ],
  },
  {
    cli: "codex",
    discovery: "codex",
    from: "stale-cache",
    fetched_at: "2026-12-03T08:00:00Z",
    models: [
      { id: "gpt-6-astra", label: "GPT-6 Astra", efforts: OFFERED.codex, default: true, source: "definition" },
      { id: "gpt-5.6-sol", label: "GPT-5.6 Sol", efforts: OFFERED.codex, default: false, source: "definition" },
      { id: "gpt-5.6-luna", label: "GPT-5.6 Luna", efforts: ["low", "medium", "ultra"], default: false, source: "definition" },
    ],
  },
  { cli: "agy", discovery: "none", from: "definition", models: [{ id: "gemini-3.1-pro-high", label: "Gemini 3.1 Pro", default: true, source: "definition" }] },
  {
    cli: "kimi",
    discovery: "none",
    from: "definition",
    models: [
      { id: "kimi-3.1-pro", label: "Kimi 3.1 Pro", default: true, source: "definition" },
      ...Array.from({ length: 40 }, (_, i) => ({ id: `kimi-alias-${i + 1}`, source: "definition" })),
    ],
  },
];

const NOT_INSTALLED = "gig is not installed on this host";

export const unknownRoleRefusal = (role: string, roles: readonly string[] = SHIPPED_ROLES) => ({
  error: `roles.${role}: "${role}" is not a known role (known: ${roles.join(", ")})`,
  field: `roles.${role}`,
});

/** Installs the stub (call before `page.goto`).
 *  - `userPresets` and `repoPresets` seed definitions; `machineDefault` selects a preset.
 *  - `registeredRoles` adds roles registered by a tool after the four shipped.
 *  - `onRename` / `onDelete` let a spec move its mocked tmux options the way the
 *    daemon does after gig accepts the operation.
 *  - `onWindowPreset` lets a spec update its mocked window state when the tab
 *    route is posted. */
const DEFAULT_CLI_STATUSES: GigCliStatusRow[] = [
  {
    name: "claude",
    display_name: "Claude Code",
    homepage: "https://docs.anthropic.com/en/docs/claude-code",
    icon: "claude",
    installed: true,
    verified: "2.1.352",
    auth: { status: "ready", method: "file", login: ["claude", "auth", "login"] },
    install: {
      methods: [
        { manager: "brew", install: ["brew", "install", "--cask", "claude-code"], upgrade: ["brew", "upgrade", "--cask", "claude-code"] },
        { manager: "npm", install: ["npm", "install", "-g", "@anthropic-ai/claude-code"], upgrade: ["npm", "install", "-g", "@anthropic-ai/claude-code@latest"] },
      ],
      acp_adapter: {
        binary: "claude-agent-acp",
        installed: false,
        methods: [
          { manager: "npm", install: ["npm", "install", "-g", "@agentclientprotocol/claude-agent-acp"], upgrade: ["npm", "install", "-g", "@agentclientprotocol/claude-agent-acp@latest"] },
        ],
      },
    },
    can: { run: true, effort: OFFERED.claude, approval: ["bypass", "ask", "plan"], resume: true, fork: true, export: true, import: true, acp: true, native: true },
  },
  {
    name: "codex",
    display_name: "OpenAI Codex CLI",
    homepage: "https://github.com/openai/codex",
    icon: "codex",
    installed: true,
    verified: "0.179.0",
    auth: { status: "unauthenticated", login: ["codex", "login"] },
    install: {
      methods: [
        { manager: "brew", install: ["brew", "install", "--cask", "codex"], upgrade: ["brew", "upgrade", "--cask", "codex"] },
        { manager: "npm", install: ["npm", "install", "-g", "@openai/codex"], upgrade: ["npm", "install", "-g", "@openai/codex@latest"] },
      ],
      acp_adapter: {
        binary: "codex-acp",
        installed: true,
        methods: [
          { manager: "brew", install: ["brew", "install", "codex-acp"], upgrade: ["brew", "upgrade", "codex-acp"] },
        ],
      },
    },
    can: { run: true, effort: OFFERED.codex, approval: ["bypass", "ask"], resume: false, fork: true, export: true, import: true, acp: true, native: false },
  },
  {
    name: "agy",
    display_name: "Antigravity CLI",
    homepage: "https://antigravity.google",
    icon: "agy",
    installed: true,
    verified: "1.6.1",
    auth: { status: "ready", method: "env", login: ["agy", "login"] },
    install: {
      methods: [{ manager: "brew", install: ["brew", "install", "--cask", "antigravity-cli"], upgrade: ["brew", "upgrade", "--cask", "antigravity-cli"] }],
    },
    can: { run: true, approval: ["bypass", "ask", "plan"], resume: false, fork: false, export: true, import: false, acp: true, native: false },
  },
  {
    name: "kimi",
    display_name: "Kimi Code CLI",
    homepage: "https://moonshotai.github.io/kimi-code/",
    icon: "kimi",
    installed: false,
    verified: "2.10.1",
    auth: { status: "not_installed", login: ["kimi", "login"] },
    install: {
      methods: [
        { manager: "brew", install: ["brew", "install", "kimi-code"], upgrade: ["brew", "upgrade", "kimi-code"] },
        { manager: "npm", install: ["npm", "install", "-g", "@moonshot-ai/kimi-code"], upgrade: ["npm", "install", "-g", "@moonshot-ai/kimi-code@latest"] },
      ],
    },
    can: { run: true, approval: ["bypass", "ask", "plan"], resume: false, fork: false, export: true, import: false, acp: true, native: false },
  },
];

const DEFAULT_QUOTAS: GigQuotaRow[] = [
  {
    cli: "codex",
    available: true,
    windows: [
      {
        name: "primary",
        used_percent: 12,
        window_minutes: 10080,
        reset_at: new Date(Date.now() + 5 * 86_400_000).toISOString(),
      },
    ],
    reset_at: new Date(Date.now() + 5 * 86_400_000).toISOString(),
    note: "plan: self_serve_business_prolite",
  },
  {
    cli: "claude",
    available: false,
    windows: [],
    note: "no local non-secret quota source",
  },
];

const DEFAULT_MCP_CLIS: GigMcpCliRow[] = [
  {
    cli: "claude",
    installed: true,
    installer: "json-map",
    path: "~/.claude.json",
    project: ".mcp.json",
    key: "mcpServers",
    found: true,
    servers: [
      {
        name: "personal",
        transport: "http",
        owner: "user",
        url: "https://user.example.com/mcp",
        header_keys: ["Authorization"],
      },
      {
        name: "linear",
        transport: "stdio",
        owner: "hexokit",
        command: ["npx", "-y", "linear-mcp"],
        env_keys: ["LINEAR_API_KEY"],
      },
    ],
  },
  {
    cli: "codex",
    installed: true,
    installer: "toml-table",
    path: "~/.codex/config.toml",
    project: ".codex/config.toml",
    key: "mcp_servers",
    found: true,
    servers: [
      {
        name: "linear",
        transport: "stdio",
        owner: "hexokit",
        command: ["npx", "-y", "linear-mcp"],
        env_keys: ["LINEAR_API_KEY"],
      },
    ],
  },
  {
    cli: "agy",
    installed: true,
    installer: "json-map",
    path: "~/.gemini/config/mcp_config.json",
    key: "mcpServers",
    found: true,
    servers: [],
  },
];

const DEFAULT_MCP_STATUS: GigMcpStatusRow[] = [
  {
    cli: "claude",
    tool: "hexokit",
    server: "linear",
    path: "~/.claude.json",
    present: true,
    current: true,
    runnable: true,
    state: "current",
  },
  {
    cli: "codex",
    tool: "hexokit",
    server: "linear",
    path: "~/.codex/config.toml",
    present: true,
    current: false,
    runnable: true,
    state: "stale",
    detail: "spec differs from mcp.d/hexokit.yaml",
  },
];

export async function stubGig(
  page: Page,
  opts: {
    installed?: boolean;
    // The before recording runs the base SPA, which replaces its entire list from this reply.
    legacyWriteReply?: boolean;
    userPresets?: Record<string, StubGigPreset>;
    repoPresets?: Record<string, StubGigPreset>;
    machineDefault?: string;
    registeredRoles?: string[];
    cliStatuses?: GigCliStatusRow[];
    quotas?: GigQuotaRow[];
    quotaWarnings?: string[];
    mcpClis?: GigMcpCliRow[];
    mcpStatus?: GigMcpStatusRow[];
    onRename?: (from: string, to: string) => void;
    onDelete?: (name: string) => void;
    onWindowPreset?: (post: WindowPresetPost) => void;
  } = {},
): Promise<GigStub> {
  const user = new Map<string, StubGigPreset>(
    Object.entries(opts.userPresets ?? {}).map(([name, p]) => [name, structuredClone(p)]),
  );
  const cliStatuses = new Map<string, GigCliStatusRow>(
    (opts.cliStatuses ?? DEFAULT_CLI_STATUSES).map((row) => [row.name, structuredClone(row)]),
  );
  const quotas = (opts.quotas ?? DEFAULT_QUOTAS).map((row) => structuredClone(row));
  const quotaWarnings = [...(opts.quotaWarnings ?? [])];
  const mcpClis = (opts.mcpClis ?? DEFAULT_MCP_CLIS).map((row) => structuredClone(row));
  const mcpStatus = (opts.mcpStatus ?? DEFAULT_MCP_STATUS).map((row) => structuredClone(row));
  let machineDefault = opts.machineDefault ?? "";
  let refusal: { error: string; field?: string } | null = null;
  let nextCliFailure: { error: string; exit_code?: number; httpStatus?: number } | null = null;
  const roles = [...SHIPPED_ROLES, ...(opts.registeredRoles ?? [])];
  const ops: GigOp[] = [];
  const windowPosts: WindowPresetPost[] = [];
  const modelsRequests: string[] = [];
  let refreshError: string | undefined;
  let models = MODELS.map((entry) => entry.from === "cache"
    ? { ...entry, fetched_at: new Date().toISOString() }
    : entry);

  const shipped = (name: string) => SHIPPED.find(([n]) => n === name)?.[1];
  const repo = new Map(Object.entries(opts.repoPresets ?? {}));
  const definition = (name: string): StubGigPreset | undefined => shipped(name) ?? user.get(name) ?? repo.get(name);
  const isShipped = (name: string) => shipped(name) !== undefined;
  const sourceOf = (name: string) => isShipped(name) ? "shipped" : user.has(name) ? "user" : "repo";
  const unknownRole = (body: StubGigPreset) => Object.keys(body.roles ?? {}).find((role) => !roles.includes(role));

  /** The preset flattened through `extends`, child over parent per field. */
  const flatten = (preset: StubGigPreset): Record<string, StubRoleSetting> => {
    const parent = preset.extends ? definition(preset.extends) : undefined;
    const out: Record<string, StubRoleSetting> = parent ? flatten(parent) : {};
    for (const [role, setting] of Object.entries(preset.roles ?? {})) out[role] = { ...(out[role] ?? {}), ...setting };
    return out;
  };

  const cliDef = (name: string) => CLIS.find((c) => c.name === name);

  const resolve = (role: string, preset: StubGigPreset) => {
    const flat = flatten(preset);
    const own = flat[role] ?? {};
    const cli = own.cli ?? (role !== "session" ? flat.worker?.cli : undefined) ?? "claude";
    const def = cliDef(cli);
    const fallback = def?.roles[role] ?? (role !== "session" ? def?.roles.worker : undefined);
    return { cli, model: own.model ?? fallback?.model ?? "", effort: own.effort ?? fallback?.effort ?? "" };
  };

  const effortsFor = ({ cli, model }: ReturnType<typeof resolve>) => {
    const fromCli = cliDef(cli)?.can.effort;
    if (!fromCli?.length) return [];
    const fromModel = models.find((entry) => entry.cli === cli)?.models.find((entry) => entry.id === model);
    return [...new Set([...fromCli, ...(fromModel?.efforts ?? [])])];
  };

  const presetDocument = (name: string, preset: StubGigPreset) => {
    const resolved = roles.map((role) => [role, resolve(role, preset)] as const).filter(([, value]) => cliDef(value.cli));
    return {
      name,
      source: sourceOf(name),
      default: machineDefault === name,
      editable: sourceOf(name) === "user",
      description: preset.description ?? "",
      ...(preset.extends ? { extends: preset.extends } : {}),
      roles: structuredClone(preset.roles ?? {}),
      applies: Object.fromEntries(resolved),
      options: Object.fromEntries(resolved.map(([role, value]) => [role, { efforts: effortsFor(value) }])),
    };
  };

  const rows = () => [
    ...SHIPPED.map(([name, p]) => ({ name, source: "shipped", builtin: name === "claude", description: p.description ?? "", ...(p.extends ? { extends: p.extends } : {}), default: machineDefault === name, session: resolve("session", p) })),
    ...[...user].map(([name, p]) => ({ name, source: "user", builtin: false, description: p.description ?? "", ...(p.extends ? { extends: p.extends } : {}), default: machineDefault === name, session: resolve("session", p) })),
    ...[...repo].map(([name, p]) => ({ name, source: "repo", builtin: false, description: p.description ?? "", ...(p.extends ? { extends: p.extends } : {}), default: machineDefault === name, session: resolve("session", p) })),
  ];

  const listDocument = (warnings: string[] = []) => ({
    installed: true,
    presets: rows(),
    machine_default: machineDefault,
    roles: roles.map((name) => ({
      name,
      source: SHIPPED_ROLES.includes(name) ? "shipped" : "registered",
      by: SHIPPED_ROLES.includes(name) ? [] : ["e2e"],
      about: "",
    })),
    clis: CLIS.map((c) => ({ name: c.name, source: "shipped", can: c.can })),
    ...(warnings.length > 0 ? { warnings } : {}),
  });

  /** gig's whole-preset validation: the first refusal wins. */
  const validate = (name: string, body: StubGigPreset): { error: string; field?: string } | null => {
    if (isShipped(name)) return { error: `"${name}" is a shipped preset and cannot be overwritten` };
    if (body.extends && !definition(body.extends)) {
      return { error: `extends: preset "${body.extends}" does not exist`, field: "extends" };
    }
    const unknown = unknownRole(body);
    if (unknown !== undefined) return unknownRoleRefusal(unknown, roles);
    for (const [role, setting] of Object.entries(body.roles ?? {})) {
      if (setting.cli && !cliDef(setting.cli)) {
        return { error: `roles.${role}.cli: unknown CLI "${setting.cli}"`, field: `roles.${role}.cli` };
      }
      if (setting.effort) {
        const values = resolve(role, body);
        const offered = effortsFor(values);
        if (!offered.includes(setting.effort)) {
          const field = `roles.${role}.effort`;
          return { error: `${field}: CLI "${values.cli}" does not offer effort "${setting.effort}" (offers: ${offered.join(", ")})`, field };
        }
      }
    }
    return null;
  };

  const fail = (route: Route, status: number, message: string) => route.fulfill({ status, json: { error: message } });

  await page.route(/\/api\/gig\//, async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname.replace(/^.*\/api\/gig\//, "");
    if (opts.installed === false) {
      if (request.method() === "GET" && (path === "presets" || path === "clis/status" || path === "quota" || path === "mcp")) {
        await route.fulfill({ json: { installed: false } });
        return;
      }
      await fail(route, 503, NOT_INSTALLED);
      return;
    }

    if (request.method() === "GET") {
      if (path === "presets") {
        await route.fulfill({ json: listDocument() });
      } else if (path === "presets/show") {
        const name = url.searchParams.get("name") ?? "";
        const preset = definition(name);
        if (!preset) {
          await fail(route, 400, `preset "${name}" does not exist`);
          return;
        }
        await route.fulfill({ json: presetDocument(name, preset) });
      } else if (path === "models") {
        modelsRequests.push("GET");
        await route.fulfill({ json: { models, warnings: [] } });
      } else if (path === "clis/status") {
        await route.fulfill({
          json: {
            installed: true,
            clis: [...cliStatuses.values()].map((row) => structuredClone(row)),
            warnings: [],
          },
        });
      } else if (path === "quota") {
        await route.fulfill({
          json: {
            installed: true,
            quotas: quotas.map((row) => structuredClone(row)),
            warnings: quotaWarnings,
          },
        });
      } else if (path === "mcp") {
        await route.fulfill({
          json: {
            installed: true,
            clis: mcpClis.map((row) => structuredClone(row)),
            status: mcpStatus.map((row) => structuredClone(row)),
            warnings: [],
          },
        });
      } else {
        await route.fallback();
      }
      return;
    }

    if (request.method() === "POST" && path === "models/refresh") {
      modelsRequests.push("POST");
      if (refreshError !== undefined) {
        const message = refreshError;
        refreshError = undefined;
        await fail(route, 400, message);
        return;
      }
      models = models.map((entry) => entry.cli === "codex"
        ? { ...entry, from: "discovered", fetched_at: new Date().toISOString() }
        : entry);
      await route.fulfill({ json: { models, warnings: ["claude: model discovery failed: service unavailable; using cached models"] } });
      return;
    }

    const body = (request.postDataJSON() ?? {}) as Record<string, unknown>;
    ops.push({ path, body });
    if (refusal !== null) {
      const problem = refusal;
      refusal = null;
      await route.fulfill({ status: 400, json: problem });
      return;
    }
    if (path === "clis/install" || path === "clis/upgrade") {
      const action = path === "clis/install" ? "install" : "upgrade";
      const cliName = String(body.cli ?? "");
      const acp = Boolean(body.acp);
      const dryRun = Boolean(body.dry_run);
      const requestedMethod = typeof body.method === "string" ? body.method : "";
      if (nextCliFailure !== null) {
        const failure = nextCliFailure;
        nextCliFailure = null;
        if (failure.httpStatus) {
          await fail(route, failure.httpStatus, failure.error);
          return;
        }
        const manager = requestedMethod || "brew";
        await route.fulfill({
          json: {
            cli: cliName,
            target: acp ? "acp" : "cli",
            binary: acp ? `${cliName}-acp` : cliName,
            action,
            manager,
            argv: [manager, action, cliName],
            dry_run: dryRun,
            exit_code: failure.exit_code ?? 1,
            error: failure.error,
          },
        });
        return;
      }
      const row = cliStatuses.get(cliName);
      if (!row) {
        await fail(route, 400, `unknown CLI "${cliName}"`);
        return;
      }
      const targetSpec = acp ? row.install.acp_adapter : row.install;
      const methods = targetSpec?.methods ?? [];
      if (!targetSpec || methods.length === 0) {
        await fail(route, 400, acp ? `${cliName} has no separate ACP adapter` : `${cliName} has no install methods`);
        return;
      }
      const picked = requestedMethod
        ? methods.find((m) => m.manager === requestedMethod)
        : methods[0];
      if (!picked) {
        await fail(route, 400, `${cliName}: unsupported method "${requestedMethod}"`);
        return;
      }
      const argv = (action === "upgrade" ? picked.upgrade : picked.install) ?? [picked.manager, action, cliName];
      const binary = acp ? row.install.acp_adapter?.binary ?? `${cliName}-acp` : cliName;
      if (!dryRun) {
        if (acp && row.install.acp_adapter) {
          row.install.acp_adapter.installed = true;
        } else if (!acp) {
          row.installed = true;
          if (row.auth.status === "not_installed") {
            row.auth = { status: "unauthenticated", login: row.auth.login ?? [cliName, "login"] };
          }
        }
      }
      await route.fulfill({
        json: {
          cli: cliName,
          target: acp ? "acp" : "cli",
          binary,
          action,
          manager: picked.manager,
          argv,
          dry_run: dryRun,
          warnings: [],
        },
      });
      return;
    }

    if (path === "mcp/install") {
      const by = typeof body.by === "string" && body.by ? body.by : "hexokit";
      if (by === "user") {
        await fail(route, 400, 'Tool name "user" is reserved for user-authored entries');
        return;
      }
      const srvName = typeof body.name === "string" ? body.name.trim() : "";
      if (!srvName) {
        await fail(route, 400, "MCP server name cannot be empty");
        return;
      }
      const argv = Array.isArray(body.argv) ? (body.argv as string[]) : undefined;
      const srvUrl = typeof body.url === "string" ? body.url : "";
      const env = (body.env && typeof body.env === "object" ? body.env : {}) as Record<string, string>;
      if (Boolean(argv?.length) === Boolean(srvUrl)) {
        await fail(route, 400, "MCP install requires exactly one transport: either argv (stdio) or url (http)");
        return;
      }
      if (srvUrl && Object.keys(env).length > 0) {
        await fail(route, 400, "env variables are only supported for stdio MCP servers");
        return;
      }
      for (const [k, v] of Object.entries(env)) {
        if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(k)) {
          await fail(route, 400, `MCP env key "${k}" is invalid`);
          return;
        }
        if (!/^\$[A-Za-z_][A-Za-z0-9_]*$/.test(v) && !["0", "1", "true", "false"].includes(v)) {
          await fail(route, 400, `MCP env "${k}" value must be a $NAME reference or boolean toggle (0, 1, true, false) — literal secrets are not allowed`);
          return;
        }
      }
      const requestedClis = Array.isArray(body.clis) && body.clis.length > 0
        ? (body.clis as string[])
        : mcpClis.filter((c) => c.installed).map((c) => c.cli);
      const dryRun = Boolean(body.dry_run);
      const actions = [];
      for (const cliName of requestedClis) {
        const row = mcpClis.find((c) => c.cli === cliName);
        if (!row) {
          await fail(route, 400, `unknown CLI "${cliName}"`);
          return;
        }
        const existingUser = row.servers.find((s) => s.name === srvName && s.owner === "user");
        if (existingUser) {
          await fail(route, 400, `server "${srvName}" in ${cliName} is user-owned and cannot be overwritten`);
          return;
        }
        if (!dryRun) {
          row.servers = [
            ...row.servers.filter((s) => !(s.name === srvName && s.owner === by)),
            {
              name: srvName,
              transport: srvUrl ? "http" : "stdio",
              owner: by,
              ...(argv ? { command: argv } : {}),
              ...(srvUrl ? { url: srvUrl } : {}),
              ...(Object.keys(env).length > 0 ? { env_keys: Object.keys(env).sort() } : {}),
            },
          ];
          const nextStatus: GigMcpStatusRow = {
            cli: cliName,
            tool: by,
            server: srvName,
            path: row.path,
            present: true,
            current: true,
            runnable: srvUrl ? null : true,
            state: "current",
          };
          const idx = mcpStatus.findIndex((st) => st.cli === cliName && st.tool === by && st.server === srvName);
          if (idx >= 0) mcpStatus[idx] = nextStatus;
          else mcpStatus.push(nextStatus);
        }
        actions.push({ cli: cliName, path: row.path, action: dryRun ? "would-write" : "written", server: srvName });
      }
      await route.fulfill({
        json: {
          by,
          name: srvName,
          spec: { transport: srvUrl ? "http" : "stdio", ...(argv ? { argv } : {}), ...(srvUrl ? { url: srvUrl } : {}), ...(Object.keys(env).length > 0 ? { env } : {}) },
          dry_run: dryRun,
          record: `~/.config/gig/mcp.d/${by}.yaml`,
          clis: actions,
          warnings: [],
        },
      });
      return;
    }

    if (path === "mcp/remove") {
      const by = typeof body.by === "string" && body.by ? body.by : "hexokit";
      if (by === "user") {
        await fail(route, 400, 'Tool name "user" is reserved for user-authored entries');
        return;
      }
      const srvName = typeof body.name === "string" ? body.name.trim() : "";
      const dryRun = Boolean(body.dry_run);
      const requestedClis = Array.isArray(body.clis) && body.clis.length > 0
        ? (body.clis as string[])
        : mcpClis.map((c) => c.cli);
      const actions = [];
      for (const cliName of requestedClis) {
        const row = mcpClis.find((c) => c.cli === cliName);
        if (!row) continue;
        const had = row.servers.some((s) => s.owner === by && (!srvName || s.name === srvName));
        if (!dryRun && had) {
          row.servers = row.servers.filter((s) => !(s.owner === by && (!srvName || s.name === srvName)));
          for (let i = mcpStatus.length - 1; i >= 0; i -= 1) {
            if (mcpStatus[i].cli === cliName && mcpStatus[i].tool === by && (!srvName || mcpStatus[i].server === srvName)) {
              mcpStatus.splice(i, 1);
            }
          }
        }
        actions.push({
          cli: cliName,
          path: row.path,
          action: had ? (dryRun ? "would-remove" : "removed") : "absent",
          ...(srvName ? { server: srvName } : {}),
        });
      }
      await route.fulfill({
        json: {
          by,
          ...(srvName ? { name: srvName } : {}),
          dry_run: dryRun,
          record: `~/.config/gig/mcp.d/${by}.yaml`,
          record_removed: !dryRun && !(Array.isArray(body.clis) && body.clis.length > 0),
          clis: actions,
          warnings: [],
        },
      });
      return;
    }

    const warnings: string[] = [];
    let written: ReturnType<typeof presetDocument> | undefined;
    if (path === "presets/put") {
      const name = String(body.name);
      const preset = structuredClone(body.preset ?? {}) as StubGigPreset;
      const problem = validate(name, preset);
      if (problem) {
        await route.fulfill({ status: 400, json: problem });
        return;
      }
      user.set(name, preset);
      written = presetDocument(name, preset);
    } else if (path === "presets/duplicate") {
      const from = String(body.from);
      const to = String(body.to);
      const source = definition(from);
      if (!source) {
        await fail(route, 400, `preset "${from}" does not exist`);
        return;
      }
      if (definition(to)) {
        await fail(route, 400, `preset "${to}" already exists`);
        return;
      }
      const unknown = unknownRole(source);
      if (unknown !== undefined) {
        await route.fulfill({ status: 400, json: unknownRoleRefusal(unknown, roles) });
        return;
      }
      const copy = structuredClone(source);
      if (body.description) copy.description = String(body.description);
      user.set(to, copy);
      written = presetDocument(to, copy);
    } else if (path === "presets/rename") {
      const from = String(body.from);
      const to = String(body.to);
      if (isShipped(from)) {
        await fail(route, 400, `"${from}" is a shipped preset and cannot be renamed`);
        return;
      }
      const moved = user.get(from);
      if (!moved || definition(to)) {
        await fail(route, 400, moved ? `preset "${to}" already exists` : `preset "${from}" does not exist`);
        return;
      }
      const unknown = unknownRole(moved);
      if (unknown !== undefined) {
        await route.fulfill({ status: 400, json: unknownRoleRefusal(unknown, roles) });
        return;
      }
      user.delete(from);
      user.set(to, moved);
      for (const p of user.values()) if (p.extends === from) p.extends = to;
      if (machineDefault === from) {
        machineDefault = to;
        warnings.push(`machine default "${from}" repointed to "${to}"`);
      }
      written = presetDocument(to, moved);
      opts.onRename?.(from, to);
    } else if (path === "presets/delete") {
      const name = String(body.name);
      if (isShipped(name)) {
        await fail(route, 400, `"${name}" is a shipped preset and cannot be removed`);
        return;
      }
      if (!user.delete(name)) {
        await fail(route, 400, `preset "${name}" does not exist`);
        return;
      }
      if (machineDefault === name) {
        machineDefault = "";
        warnings.push(`machine default "${name}" cleared`);
      }
      opts.onDelete?.(name);
    } else if (path === "presets/use") {
      const name = body.name;
      if (name === null) {
        machineDefault = "";
      } else if (typeof name === "string" && definition(name)) {
        machineDefault = name;
      } else {
        await fail(route, 400, `preset "${String(name)}" does not exist`);
        return;
      }
    } else {
      await route.fallback();
      return;
    }
    await route.fulfill({ json: opts.legacyWriteReply ? listDocument(warnings) : {
      presets: rows(),
      machine_default: machineDefault,
      ...(written && { preset: written }),
      ...(warnings.length > 0 && { warnings }),
    } });
  });

  await page.route("**/api/windows/*/agent-preset*", async (route) => {
    const url = new URL(route.request().url());
    const windowId = decodeURIComponent(url.pathname.split("/")[3] ?? "");
    const post: WindowPresetPost = {
      windowId,
      server: url.searchParams.get("server"),
      body: route.request().postDataJSON() as { agent_preset: string | null },
    };
    windowPosts.push(post);
    opts.onWindowPreset?.(post);
    await route.fulfill({ json: { ok: true } });
  });

  return {
    ops,
    windowPosts,
    modelsRequests,
    failNextRefresh: (message) => { refreshError = message; },
    machineDefault: () => machineDefault,
    userPreset: (name) => (user.has(name) ? structuredClone(user.get(name)) : undefined),
    refuseNextWrite: (message, field) => {
      refusal = { error: message, field };
    },
    failNextCliAction: (failure) => {
      nextCliFailure = failure;
    },
  };
}
