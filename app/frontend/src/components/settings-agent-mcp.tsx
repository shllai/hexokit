import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  getGigMcp,
  installGigMcp,
  removeGigMcp,
  type GigMcpDocument,
  type GigMcpStatusRow,
  type GigMcpStatusState,
} from "@/api/client";
import { controlClass } from "@/components/control";
import { INPUT_FOCUS } from "@/components/controls";
import { SETTINGS_TOGGLE_BASE } from "@/components/settings-controls";
import {
  dangerButtonClass,
  errorMessage,
  primaryButtonClass,
  SettingsSection,
  smallButtonClass,
} from "@/components/settings-agents-shared";
import { SETTINGS_PLACES } from "@/lib/settings-address";

type McpLoadState =
  | { status: "loading" }
  | { status: "error"; message: string }
  | { status: "ready"; doc: GigMcpDocument };

type AggregatedCliStatus = {
  cli: string;
  status?: GigMcpStatusRow;
};

type AggregatedMcpServer = {
  key: string;
  name: string;
  owner: string;
  transport: string;
  command?: string[];
  url?: string;
  envKeys: string[];
  headerKeys: string[];
  clis: AggregatedCliStatus[];
};

type EnvDraftRow = {
  id: number;
  key: string;
  value: string;
};

function tokenizeCommand(raw: string): string[] {
  const tokens: string[] = [];
  let current = "";
  let quote: '"' | "'" | null = null;
  let inToken = false;

  for (let i = 0; i < raw.length; i += 1) {
    const ch = raw[i];
    if (quote) {
      if (ch === quote) {
        quote = null;
      } else if (ch === "\\" && quote === '"' && i + 1 < raw.length) {
        i += 1;
        current += raw[i];
      } else {
        current += ch;
      }
      inToken = true;
      continue;
    }
    if (ch === '"' || ch === "'") {
      quote = ch;
      inToken = true;
      continue;
    }
    if (/\s/.test(ch)) {
      if (inToken) {
        tokens.push(current);
        current = "";
        inToken = false;
      }
      continue;
    }
    current += ch;
    inToken = true;
  }
  if (inToken) {
    tokens.push(current);
  }
  return tokens;
}

function statusPillClass(state: GigMcpStatusState): string {
  switch (state) {
    case "current":
      return "text-signal-green border-signal-green/60";
    case "stale":
      return "text-signal-yellow border-signal-yellow/60";
    case "dangling":
    case "missing":
    case "unreadable":
      return "text-signal-red border-signal-red/60";
    case "unknown":
      return "text-text-secondary border-border";
  }
}

function aggregateMcpServers(doc: Extract<GigMcpDocument, { installed: true }>): AggregatedMcpServer[] {
  const byKey = new Map<string, AggregatedMcpServer>();
  const statusMap = new Map<string, GigMcpStatusRow>();
  for (const st of doc.status) {
    statusMap.set(`${st.cli}\0${st.tool}\0${st.server}`, st);
  }

  for (const cliRow of doc.clis) {
    for (const srv of cliRow.servers) {
      const key = `${srv.name}\0${srv.owner}`;
      let entry = byKey.get(key);
      if (!entry) {
        entry = {
          key,
          name: srv.name,
          owner: srv.owner,
          transport: srv.transport || (srv.url ? "http" : "stdio"),
          command: srv.command,
          url: srv.url,
          envKeys: [...(srv.env_keys ?? [])],
          headerKeys: [...(srv.header_keys ?? [])],
          clis: [],
        };
        byKey.set(key, entry);
      } else {
        for (const ek of srv.env_keys ?? []) {
          if (!entry.envKeys.includes(ek)) entry.envKeys.push(ek);
        }
        for (const hk of srv.header_keys ?? []) {
          if (!entry.headerKeys.includes(hk)) entry.headerKeys.push(hk);
        }
        if (!entry.command?.length && srv.command?.length) entry.command = srv.command;
        if (!entry.url && srv.url) entry.url = srv.url;
      }
      const matchedStatus = statusMap.get(`${cliRow.cli}\0${srv.owner}\0${srv.name}`);
      if (!entry.clis.some((c) => c.cli === cliRow.cli)) {
        entry.clis.push({ cli: cliRow.cli, status: matchedStatus });
      }
    }
  }

  // Include any dangling/missing status rows whose entry is absent from cliRow.servers.
  for (const st of doc.status) {
    const key = `${st.server}\0${st.tool}`;
    let entry = byKey.get(key);
    if (!entry) {
      entry = {
        key,
        name: st.server,
        owner: st.tool,
        transport: "stdio",
        envKeys: [],
        headerKeys: [],
        clis: [],
      };
      byKey.set(key, entry);
    }
    if (!entry.clis.some((c) => c.cli === st.cli)) {
      entry.clis.push({ cli: st.cli, status: st });
    }
  }

  return [...byKey.values()];
}

export function AgentMcpSection() {
  const [state, setState] = useState<McpLoadState>({ status: "loading" });
  const [refreshing, setRefreshing] = useState(false);
  const [showAddForm, setShowAddForm] = useState(false);
  const [name, setName] = useState("");
  const [transport, setTransport] = useState<"stdio" | "http">("stdio");
  const [command, setCommand] = useState("");
  const [url, setUrl] = useState("");
  const [envRows, setEnvRows] = useState<EnvDraftRow[]>([]);
  const nextEnvIdRef = useRef(1);
  const [targetClis, setTargetClis] = useState<string[]>([]);
  const [installing, setInstalling] = useState(false);
  const [formError, setFormError] = useState("");
  const [sectionFeedback, setSectionFeedback] = useState<{ kind: "success" | "error"; message: string } | null>(null);
  const [removingKey, setRemovingKey] = useState<string | null>(null);
  const mountedRef = useRef(true);

  const loadMcp = useCallback(async (isRefresh = false) => {
    if (isRefresh) setRefreshing(true);
    try {
      const doc = await getGigMcp();
      if (!mountedRef.current) return;
      setState({ status: "ready", doc });
    } catch (err) {
      if (!mountedRef.current) return;
      setState({ status: "error", message: errorMessage(err) });
    } finally {
      if (mountedRef.current && isRefresh) setRefreshing(false);
    }
  }, []);

  useEffect(() => {
    mountedRef.current = true;
    void loadMcp(false);
    return () => {
      mountedRef.current = false;
    };
  }, [loadMcp]);

  const aggregated = useMemo(() => {
    if (state.status !== "ready" || !state.doc.installed) return [];
    return aggregateMcpServers(state.doc);
  }, [state]);

  const installedCliNames = useMemo(() => {
    if (state.status !== "ready" || !state.doc.installed) return [];
    const installed = state.doc.clis.filter((c) => c.installed).map((c) => c.cli);
    return installed.length > 0 ? installed : state.doc.clis.map((c) => c.cli);
  }, [state]);

  const resetForm = useCallback(() => {
    setName("");
    setTransport("stdio");
    setCommand("");
    setUrl("");
    setEnvRows([]);
    setTargetClis([]);
    setFormError("");
  }, []);

  const handleToggleAdd = useCallback(() => {
    setShowAddForm((prev) => {
      if (prev) resetForm();
      return !prev;
    });
    setFormError("");
  }, [resetForm]);

  const handleToggleCli = useCallback((cli: string) => {
    setTargetClis((prev) =>
      prev.includes(cli) ? prev.filter((c) => c !== cli) : [...prev, cli],
    );
  }, []);

  const handleAddEnvRow = useCallback(() => {
    const id = nextEnvIdRef.current;
    nextEnvIdRef.current += 1;
    setEnvRows((prev) => [...prev, { id, key: "", value: "" }]);
  }, []);

  const handleInstall = useCallback(
    async (e: React.FormEvent) => {
      e.preventDefault();
      if (installing) return;
      setFormError("");
      setSectionFeedback(null);

      const trimmedName = name.trim();
      if (!trimmedName) {
        setFormError("Server name is required.");
        return;
      }

      if (transport === "stdio") {
        const argv = tokenizeCommand(command);
        if (argv.length === 0) {
          setFormError("Command is required for stdio servers.");
          return;
        }
        const env: Record<string, string> = {};
        for (const row of envRows) {
          const k = row.key.trim();
          const v = row.value.trim();
          if (k === "" && v === "") continue;
          env[k] = v;
        }
        setInstalling(true);
        try {
          const res = await installGigMcp({
            name: trimmedName,
            argv,
            ...(Object.keys(env).length > 0 ? { env } : {}),
            ...(targetClis.length > 0 ? { clis: targetClis } : {}),
          });
          if (!mountedRef.current) return;
          resetForm();
          setShowAddForm(false);
          setSectionFeedback({
            kind: "success",
            message: `Installed "${res.name}" across ${res.clis.length} CLI${res.clis.length === 1 ? "" : "s"}.`,
          });
          await loadMcp(false);
        } catch (err) {
          if (!mountedRef.current) return;
          setFormError(errorMessage(err));
        } finally {
          if (mountedRef.current) setInstalling(false);
        }
        return;
      }

      const trimmedUrl = url.trim();
      if (!trimmedUrl) {
        setFormError("URL is required for HTTP/SSE servers.");
        return;
      }
      setInstalling(true);
      try {
        const res = await installGigMcp({
          name: trimmedName,
          url: trimmedUrl,
          ...(targetClis.length > 0 ? { clis: targetClis } : {}),
        });
        if (!mountedRef.current) return;
        resetForm();
        setShowAddForm(false);
        setSectionFeedback({
          kind: "success",
          message: `Installed "${res.name}" across ${res.clis.length} CLI${res.clis.length === 1 ? "" : "s"}.`,
        });
        await loadMcp(false);
      } catch (err) {
        if (!mountedRef.current) return;
        setFormError(errorMessage(err));
      } finally {
        if (mountedRef.current) setInstalling(false);
      }
    },
    [command, envRows, installing, loadMcp, name, resetForm, targetClis, transport, url],
  );

  const handleRemove = useCallback(
    async (entry: AggregatedMcpServer) => {
      if (entry.owner === "user" || removingKey !== null) return;
      setRemovingKey(entry.key);
      setSectionFeedback(null);
      try {
        await removeGigMcp({ by: entry.owner, name: entry.name });
        if (!mountedRef.current) return;
        setSectionFeedback({
          kind: "success",
          message: `Removed "${entry.name}".`,
        });
        await loadMcp(false);
      } catch (err) {
        if (!mountedRef.current) return;
        setSectionFeedback({
          kind: "error",
          message: errorMessage(err),
        });
      } finally {
        if (mountedRef.current) setRemovingKey(null);
      }
    },
    [loadMcp, removingKey],
  );

  const inputClass = `w-full bg-transparent text-text-primary px-2 py-1.5 border border-border rounded text-xs ${INPUT_FOCUS} placeholder:text-text-secondary disabled:opacity-40`;

  return (
    <SettingsSection
      title="MCP Servers"
      job="Inspect and manage MCP servers configured across installed agent CLIs."
      testId="agent-mcp-section"
      anchor={SETTINGS_PLACES.agentMcp}
      action={
        <div className="flex flex-wrap items-center gap-1.5">
          {state.status === "ready" && state.doc.installed && (
            <button
              type="button"
              onClick={handleToggleAdd}
              className={showAddForm ? smallButtonClass : primaryButtonClass}
            >
              {showAddForm ? "Cancel" : "+ Add server"}
            </button>
          )}
          <button
            type="button"
            onClick={() => void loadMcp(true)}
            disabled={refreshing || state.status === "loading"}
            className={smallButtonClass}
          >
            {refreshing ? "Refreshing…" : "Refresh"}
          </button>
        </div>
      }
    >
      {state.status === "loading" && (
        <p className="text-xs text-text-secondary">Loading MCP servers…</p>
      )}
      {state.status === "error" && (
        <p role="alert" className="text-xs text-signal-red">
          {state.message}
        </p>
      )}
      {state.status === "ready" && !state.doc.installed && (
        <p className="text-xs text-text-secondary">
          gig isn&apos;t installed on this host.
        </p>
      )}

      {showAddForm && state.status === "ready" && state.doc.installed && (
        <form
          onSubmit={(e) => void handleInstall(e)}
          data-testid="agent-mcp-add-form"
          className="p-2.5 border border-border rounded bg-bg-card flex flex-col gap-2.5"
        >
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
            <div>
              <label htmlFor="mcp-server-name" className="block text-[11px] text-text-secondary mb-1">
                Name
              </label>
              <input
                id="mcp-server-name"
                type="text"
                aria-label="MCP server name"
                value={name}
                onChange={(e) => setName(e.target.value)}
                disabled={installing}
                placeholder="linear"
                className={inputClass}
              />
            </div>

            <div>
              <span className="block text-[11px] text-text-secondary mb-1">Transport</span>
              <div role="radiogroup" aria-label="MCP transport" className="flex gap-1.5">
                {(["stdio", "http"] as const).map((mode) => (
                  <button
                    key={mode}
                    type="button"
                    role="radio"
                    aria-checked={transport === mode}
                    disabled={installing}
                    onClick={() => {
                      setTransport(mode);
                      setFormError("");
                    }}
                    className={controlClass({
                      variant: "toggle",
                      base: SETTINGS_TOGGLE_BASE,
                      pressed: transport === mode,
                      disabled: installing,
                    })}
                  >
                    {mode === "http" ? "URL" : "stdio"}
                  </button>
                ))}
              </div>
            </div>
          </div>

          {transport === "stdio" ? (
            <>
              <div>
                <label htmlFor="mcp-server-command" className="block text-[11px] text-text-secondary mb-1">
                  Command
                </label>
                <input
                  id="mcp-server-command"
                  type="text"
                  aria-label="MCP command"
                  value={command}
                  onChange={(e) => setCommand(e.target.value)}
                  disabled={installing}
                  placeholder="npx -y linear-mcp"
                  className={inputClass}
                />
              </div>

              <div className="flex flex-col gap-1.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="text-[11px] text-text-secondary">Environment references</span>
                  <button
                    type="button"
                    onClick={handleAddEnvRow}
                    disabled={installing}
                    className={smallButtonClass}
                  >
                    + Add env
                  </button>
                </div>
                {envRows.map((row) => (
                  <div key={row.id} className="flex flex-wrap sm:flex-nowrap items-center gap-1.5">
                    <input
                      type="text"
                      aria-label="Env var name"
                      value={row.key}
                      disabled={installing}
                      onChange={(e) =>
                        setEnvRows((prev) =>
                          prev.map((r) => (r.id === row.id ? { ...r, key: e.target.value } : r)),
                        )
                      }
                      placeholder="LINEAR_API_KEY"
                      className={`${inputClass} sm:w-44`}
                    />
                    <input
                      type="text"
                      aria-label="Env var value"
                      value={row.value}
                      disabled={installing}
                      onChange={(e) =>
                        setEnvRows((prev) =>
                          prev.map((r) => (r.id === row.id ? { ...r, value: e.target.value } : r)),
                        )
                      }
                      placeholder="$LINEAR_API_KEY"
                      className={inputClass}
                    />
                    <button
                      type="button"
                      aria-label="Remove env row"
                      disabled={installing}
                      onClick={() => setEnvRows((prev) => prev.filter((r) => r.id !== row.id))}
                      className={smallButtonClass}
                    >
                      ×
                    </button>
                  </div>
                ))}
                <p className="text-[10px] text-text-secondary">
                  Use $VAR references or 0/1/true/false — literal secrets are rejected.
                </p>
              </div>
            </>
          ) : (
            <div>
              <label htmlFor="mcp-server-url" className="block text-[11px] text-text-secondary mb-1">
                URL
              </label>
              <input
                id="mcp-server-url"
                type="text"
                aria-label="MCP server URL"
                value={url}
                onChange={(e) => setUrl(e.target.value)}
                disabled={installing}
                placeholder="https://mcp.example.com/sse"
                className={inputClass}
              />
            </div>
          )}

          {installedCliNames.length > 0 && (
            <div>
              <span className="block text-[11px] text-text-secondary mb-1">
                Target CLIs (optional — leave unchecked for all installed CLIs)
              </span>
              <div className="flex flex-wrap gap-2">
                {installedCliNames.map((cli) => (
                  <label key={cli} className="inline-flex items-center gap-1.5 text-xs text-text-primary cursor-pointer">
                    <input
                      type="checkbox"
                      checked={targetClis.includes(cli)}
                      disabled={installing}
                      onChange={() => handleToggleCli(cli)}
                      className="accent-accent-green"
                    />
                    <span>{cli}</span>
                  </label>
                ))}
              </div>
            </div>
          )}

          {formError && (
            <p role="alert" className="text-[11px] text-signal-red break-words">
              {formError}
            </p>
          )}

          <div className="flex flex-wrap items-center gap-2">
            <button type="submit" disabled={installing} className={primaryButtonClass}>
              {installing ? "Installing…" : "Install"}
            </button>
          </div>
        </form>
      )}

      {sectionFeedback && (
        <p
          role={sectionFeedback.kind === "error" ? "alert" : "status"}
          className={`text-[11px] break-words ${
            sectionFeedback.kind === "error" ? "text-signal-red" : "text-signal-green"
          }`}
        >
          {sectionFeedback.message}
        </p>
      )}

      {state.status === "ready" && state.doc.installed && aggregated.length === 0 && (
        <p className="text-xs text-text-secondary">
          No MCP servers configured across installed CLIs.
        </p>
      )}

      {state.status === "ready" && state.doc.installed && aggregated.length > 0 && (
        <div className="divide-y divide-border/40">
          {aggregated.map((entry) => {
            const isUser = entry.owner === "user";
            const isRemoving = removingKey === entry.key;
            const summary = entry.command?.length
              ? entry.command.join(" ")
              : entry.url ?? "";

            return (
              <div
                key={entry.key}
                data-testid={`agent-mcp-row-${entry.owner}-${entry.name}`}
                className="py-2.5 first:pt-0 last:pb-0 flex flex-col gap-1.5 min-w-0"
              >
                <div className="flex flex-wrap items-center justify-between gap-2 min-w-0">
                  <div className="flex flex-wrap items-center gap-1.5 min-w-0">
                    <span className="text-xs font-medium text-text-primary break-all">
                      {entry.name}
                    </span>
                    <span
                      data-testid={`agent-mcp-owner-${entry.owner}-${entry.name}`}
                      className={`px-1.5 py-px border rounded text-[10px] ${
                        isUser
                          ? "text-text-secondary border-border"
                          : "text-accent border-accent/60"
                      }`}
                    >
                      {entry.owner}
                    </span>
                    <span className="px-1.5 py-px border border-border/60 rounded text-[10px] text-text-secondary">
                      {entry.transport}
                    </span>
                  </div>

                  {!isUser && (
                    <button
                      type="button"
                      disabled={removingKey !== null}
                      onClick={() => void handleRemove(entry)}
                      className={dangerButtonClass}
                    >
                      {isRemoving ? "Removing…" : "Remove"}
                    </button>
                  )}
                </div>

                {summary && (
                  <code className="text-[11px] text-text-secondary break-all">
                    {summary}
                  </code>
                )}

                {(entry.envKeys.length > 0 || entry.headerKeys.length > 0) && (
                  <div className="flex flex-wrap items-center gap-1.5 text-[10px] text-text-secondary">
                    {entry.envKeys.map((k) => (
                      <span
                        key={`env:${k}`}
                        className="px-1.5 py-px border border-border rounded bg-bg-card"
                      >
                        env: {k}
                      </span>
                    ))}
                    {entry.headerKeys.map((k) => (
                      <span
                        key={`header:${k}`}
                        className="px-1.5 py-px border border-border rounded bg-bg-card"
                      >
                        header: {k}
                      </span>
                    ))}
                  </div>
                )}

                <div className="flex flex-wrap items-center gap-1.5">
                  {entry.clis.map(({ cli, status }) => (
                    <span
                      key={cli}
                      title={status?.detail || undefined}
                      className={`px-1.5 py-px border rounded text-[10px] ${
                        status ? statusPillClass(status.state) : "text-text-secondary border-border"
                      }`}
                    >
                      {cli}
                      {status ? ` · ${status.state}` : ""}
                    </span>
                  ))}
                </div>
              </div>
            );
          })}
        </div>
      )}

      {state.status === "ready" &&
        state.doc.installed &&
        (state.doc.warnings?.length ?? 0) > 0 && (
          <div role="status" className="text-[10px] text-signal-yellow space-y-0.5">
            {state.doc.warnings?.map((w) => (
              <p key={w}>{w}</p>
            ))}
          </div>
        )}
    </SettingsSection>
  );
}
