/**
 * Stateful `/api/linear/auth/*` and multi-org `/api/plans` stub shared by the
 * `linear-auth` Playwright E2E spec and `just demo linear-auth` recordings.
 * Never mutates host settings or real Linear credentials.
 */
import type { Page } from "@playwright/test";
import type { LinearAccountMetadata, LinearAuthStatus } from "../../src/api/client";
import { mockPlanDag, PLAN_ID, PLAN_SERVER } from "./_plan-dag-mock";

export const ACME_PLAN_ID = "a1b2c3d4e5f6";
export { PLAN_ID, PLAN_SERVER };

export type LinearAuthStub = {
  accounts: LinearAccountMetadata[];
  oauthClientID: string;
  oauthRedirectURI: string;
  oauthStartCalls: Array<Record<string, unknown>>;
  oauthCompleteCalls: Array<Record<string, unknown>>;
  apiKeyCalls: Array<Record<string, unknown>>;
  removeCalls: Array<{ org_slug: string }>;
  settingsWrites: Array<Record<string, unknown>>;
  policyMutationsByOrg: Array<{ org_slug: string; slug_id: string; merge_mode?: string }>;
};

const DEFAULT_OAUTH_CLIENT_ID = "d589592c7c30a8d3e8712eee9bd6f70b";
const DEFAULT_OAUTH_REDIRECT_URI = "https://shll.ai/oauth/linear/callback/";

export function sampleShllAccount(overrides: Partial<LinearAccountMetadata> = {}): LinearAccountMetadata {
  return {
    org_id: "org-shllai",
    org_slug: "shllai",
    org_name: "shll.ai",
    viewer_id: "usr-shll",
    viewer_name: "Sahil",
    viewer_email: "dev@shll.ai",
    auth_kind: "oauth",
    source: "accounts",
    removable: true,
    client_id: "lin_oauth_shll_demo",
    expires_at: new Date(Date.now() + 18 * 3_600_000).toISOString(),
    has_refresh_token: true,
    expired: false,
    rate_limit: {
      limit: 1500,
      remaining: 1380,
      has_quota: true,
      reset_at: new Date(Date.now() + 32 * 60_000).toISOString(),
    },
    ...overrides,
  };
}

export function sampleAcmeAccount(overrides: Partial<LinearAccountMetadata> = {}): LinearAccountMetadata {
  return {
    org_id: "org-acme",
    org_slug: "acme",
    org_name: "Acme Corp",
    viewer_id: "usr-acme",
    viewer_name: "Alex",
    viewer_email: "ops@acme.com",
    auth_kind: "api_key",
    source: "accounts",
    removable: true,
    rate_limit: {
      limit: 1500,
      remaining: 240,
      has_quota: true,
      reset_at: new Date(Date.now() + 14 * 60_000).toISOString(),
    },
    ...overrides,
  };
}

export function sampleEnvAccount(): LinearAccountMetadata {
  return {
    org_slug: "env",
    org_name: "",
    viewer_email: "",
    auth_kind: "api_key",
    source: "env",
    removable: false,
  };
}

export async function mockLinearAuth(
  page: Page,
  options?: {
    initialAccounts?: LinearAccountMetadata[];
    oauthClientID?: string;
    oauthRedirectURI?: string;
    oauthClientIDConfigured?: boolean;
  },
): Promise<LinearAuthStub> {
  const stub: LinearAuthStub = {
    accounts: options?.initialAccounts ? options.initialAccounts.map((a) => ({ ...a })) : [],
    oauthClientID: options?.oauthClientID ?? "",
    oauthRedirectURI: options?.oauthRedirectURI ?? "",
    oauthStartCalls: [],
    oauthCompleteCalls: [],
    apiKeyCalls: [],
    removeCalls: [],
    settingsWrites: [],
    policyMutationsByOrg: [],
  };

  let acmeMergeMode = "merge-auto";

  // Prevent window.open from spawning real browser tabs during E2E / demo runs.
  await page.addInitScript(() => {
    (window as unknown as { __openedOAuthUrls?: string[] }).__openedOAuthUrls = [];
    window.open = ((url?: string | URL) => {
      if (url) {
        (window as unknown as { __openedOAuthUrls: string[] }).__openedOAuthUrls.push(String(url));
      }
      return null;
    }) as typeof window.open;
  });

  // Base workspace + Plan DAG mock (provides /api/servers, /ws/state, /api/plans/:id).
  await mockPlanDag(page, {
    extraServers: ["sandbox"],
    extraPlans: [
      {
        slug_id: ACME_PLAN_ID,
        org_slug: "acme",
        org_name: "Acme Corp",
        name: "Acme Platform Cutover",
        workspaces: ["sandbox"],
        counts: {
          needs_you: 1,
          ai_ready: 2,
          running: 1,
          in_review: 0,
          waiting_capacity: 0,
          blocked: 0,
          backlog: 1,
          done: 4,
        },
        hitl_quiescent: false,
        plan_complete: false,
      },
    ],
  });

  const buildStatus = (): LinearAuthStatus => {
    const clientIDConfigured =
      options?.oauthClientIDConfigured === false ? Boolean(stub.oauthClientID) : true;
    return {
      configured: stub.accounts.length > 0,
      env_override: stub.accounts.some((a) => a.source === "env"),
      oauth_client_id_configured: clientIDConfigured,
      using_default_oauth_app: options?.oauthClientIDConfigured !== false && !stub.oauthClientID,
      oauth_redirect_uri: stub.oauthRedirectURI || DEFAULT_OAUTH_REDIRECT_URI,
      accounts: stub.accounts,
    };
  };

  // Intercept /api/settings writes to linear.oauth_* so rig files stay untouched.
  await page.route("**/api/settings", async (route) => {
    const req = route.request();
    if (req.method() === "POST") {
      const body = JSON.parse(req.postData() || "{}") as Record<string, unknown>;
      stub.settingsWrites.push(body);
      const values = (body.values as Record<string, unknown> | undefined) ?? body;
      if ("linear.oauth_client_id" in values || "linear.oauth_redirect_uri" in values) {
        if ("linear.oauth_client_id" in values) {
          const val = values["linear.oauth_client_id"];
          stub.oauthClientID = typeof val === "string" ? val : "";
        }
        if ("linear.oauth_redirect_uri" in values) {
          const val = values["linear.oauth_redirect_uri"];
          stub.oauthRedirectURI = typeof val === "string" ? val : "";
        }
        await route.fulfill({
          status: 200,
          contentType: "application/json",
          body: JSON.stringify({ ok: true }),
        });
        return;
      }
    }
    await route.fallback();
  });

  // Intercept /api/plans to tag PLAN_ID with shllai, serve ACME_PLAN_ID detail + policy, and filter by connected orgs.
  await page.route("**/api/plans**", async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    const connectedSlugs = new Set(stub.accounts.map((a) => a.org_slug));

    if (req.method() === "GET" && url.pathname === "/api/plans") {
      const allPlans = [
        {
          slug_id: PLAN_ID,
          org_slug: "shllai",
          org_name: "shll.ai",
          name: "HexoKit Cutover",
          workspaces: [PLAN_SERVER],
          counts: {
            needs_you: 2,
            ai_ready: 1,
            running: 1,
            in_review: 1,
            waiting_capacity: 0,
            blocked: 0,
            backlog: 0,
            done: 5,
          },
          hitl_quiescent: false,
          plan_complete: false,
        },
        {
          slug_id: ACME_PLAN_ID,
          org_slug: "acme",
          org_name: "Acme Corp",
          name: "Acme Platform Cutover",
          workspaces: ["sandbox"],
          counts: {
            needs_you: 1,
            ai_ready: 2,
            running: 1,
            in_review: 0,
            waiting_capacity: 0,
            blocked: 0,
            backlog: 1,
            done: 4,
          },
          hitl_quiescent: false,
          plan_complete: false,
        },
      ];
      const plans =
        stub.accounts.length === 0
          ? []
          : allPlans.filter((p) => connectedSlugs.has(p.org_slug));
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ configured: stub.accounts.length > 0, plans }),
      });
      return;
    }

    if (req.method() === "GET" && url.pathname === `/api/plans/${ACME_PLAN_ID}`) {
      if (!connectedSlugs.has("acme")) {
        await route.fulfill({
          status: 404,
          contentType: "application/json",
          body: JSON.stringify({ error: "linear account not found: acme" }),
        });
        return;
      }
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          project: {
            slug_id: ACME_PLAN_ID,
            org_slug: "acme",
            org_name: "Acme Corp",
            name: "Acme Platform Cutover",
            url: `https://linear.app/acme/project/acme-platform-${ACME_PLAN_ID}`,
            policy: {
              authority: "build",
              merge_mode: acmeMergeMode,
              review_cap: 1,
              default_repo: "acme-web",
            },
          },
          workspaces: ["sandbox"],
          issues: [
            {
              identifier: "ACM-1",
              title: "Provision Acme staging cluster",
              url: "https://linear.app/acme/issue/ACM-1",
              kind: "build",
              actor: "ai",
              repo: "acme-web",
              canonical_state: "Ready",
              bucket: "AI_READY",
              tabs: [],
              pr: null,
            },
          ],
          human_queue: [],
          clear_queue: [],
          hitl_quiescent: true,
          plan_complete: false,
        }),
      });
      return;
    }

    if (req.method() === "POST" && url.pathname === `/api/plans/${ACME_PLAN_ID}/policy`) {
      if (!connectedSlugs.has("acme")) {
        await route.fulfill({
          status: 404,
          contentType: "application/json",
          body: JSON.stringify({ error: "linear account not found: acme" }),
        });
        return;
      }
      const patch = JSON.parse(req.postData() || "{}") as { merge_mode?: string };
      if (patch.merge_mode) acmeMergeMode = patch.merge_mode;
      stub.policyMutationsByOrg.push({
        org_slug: "acme",
        slug_id: ACME_PLAN_ID,
        merge_mode: patch.merge_mode,
      });
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          project_slug: ACME_PLAN_ID,
          policy: {
            authority: "build",
            merge_mode: acmeMergeMode,
            review_cap: 1,
            default_repo: "acme-web",
          },
          woke: [{ workspace: "sandbox", loop: true }],
          unreadable: [],
        }),
      });
      return;
    }

    if (req.method() === "POST" && url.pathname === `/api/plans/${PLAN_ID}/policy`) {
      const patch = JSON.parse(req.postData() || "{}") as { merge_mode?: string };
      stub.policyMutationsByOrg.push({
        org_slug: "shllai",
        slug_id: PLAN_ID,
        merge_mode: patch.merge_mode,
      });
      await route.fallback();
      return;
    }

    if (req.method() === "GET" && url.pathname === `/api/plans/${PLAN_ID}`) {
      await route.fallback();
      return;
    }

    await route.fallback();
  });

  // Intercept /api/linear/auth/* endpoints.
  await page.route("**/api/linear/auth/status", async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify(buildStatus()),
    });
  });

  await page.route("**/api/linear/auth/oauth/start", async (route) => {
    const body = JSON.parse(route.request().postData() || "{}") as Record<string, unknown>;
    stub.oauthStartCalls.push(body);
    const clientID =
      (typeof body.client_id === "string" && body.client_id.trim()) ||
      stub.oauthClientID ||
      (options?.oauthClientIDConfigured === false ? "" : DEFAULT_OAUTH_CLIENT_ID);
    if (!clientID) {
      await route.fulfill({
        status: 400,
        contentType: "application/json",
        body: JSON.stringify({
          error: "Linear OAuth client_id is not configured (set LINEAR_OAUTH_CLIENT_ID or linear.oauth_client_id)",
        }),
      });
      return;
    }
    const state = `st_e2e_${stub.oauthStartCalls.length}`;
    const redirectURI =
      (typeof body.redirect_uri === "string" && body.redirect_uri.trim()) ||
      stub.oauthRedirectURI ||
      DEFAULT_OAUTH_REDIRECT_URI;
    const authorizeURL = `https://linear.app/oauth/authorize?client_id=${encodeURIComponent(clientID)}&redirect_uri=${encodeURIComponent(redirectURI)}&state=${state}&response_type=code`;
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        authorize_url: authorizeURL,
        state,
        redirect_uri: redirectURI,
        expires_at: new Date(Date.now() + 10 * 60_000).toISOString(),
      }),
    });
  });

  await page.route("**/api/linear/auth/oauth/complete", async (route) => {
    const body = JSON.parse(route.request().postData() || "{}") as Record<string, unknown>;
    stub.oauthCompleteCalls.push(body);
    const cb = typeof body.callback_url === "string" ? body.callback_url : "";
    if (cb.includes("error=access_denied")) {
      await route.fulfill({
        status: 400,
        contentType: "application/json",
        body: JSON.stringify({ error: "Linear OAuth failed: access_denied" }),
      });
      return;
    }
    const shll = sampleShllAccount();
    stub.accounts = [shll, ...stub.accounts.filter((a) => a.org_slug !== shll.org_slug)];
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify(shll),
    });
  });

  await page.route("**/api/linear/auth/key", async (route) => {
    const body = JSON.parse(route.request().postData() || "{}") as Record<string, unknown>;
    stub.apiKeyCalls.push(body);
    const key = typeof body.api_key === "string" ? body.api_key.trim() : "";
    if (!key.startsWith("lin_api_") || key.length < 16) {
      await route.fulfill({
        status: 400,
        contentType: "application/json",
        body: JSON.stringify({ error: "Linear API key must start with lin_api_ and be at least 16 characters" }),
      });
      return;
    }
    if (key.includes("unauthorized")) {
      await route.fulfill({
        status: 401,
        contentType: "application/json",
        body: JSON.stringify({ error: "Linear verification failed: HTTP 401 [REDACTED]" }),
      });
      return;
    }
    const acme = sampleAcmeAccount();
    stub.accounts = [...stub.accounts.filter((a) => a.org_slug !== acme.org_slug), acme];
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify(acme),
    });
  });

  await page.route("**/api/linear/auth/remove", async (route) => {
    const body = JSON.parse(route.request().postData() || "{}") as { org_slug?: string };
    const slug = (body.org_slug || "").trim().toLowerCase();
    stub.removeCalls.push({ org_slug: slug });
    const target = stub.accounts.find((a) => a.org_slug === slug);
    if (!target) {
      await route.fulfill({
        status: 404,
        contentType: "application/json",
        body: JSON.stringify({ error: "linear account not found" }),
      });
      return;
    }
    if (!target.removable) {
      await route.fulfill({
        status: 409,
        contentType: "application/json",
        body: JSON.stringify({ error: "linear account is read-only (configured via LINEAR_API_KEY env)" }),
      });
      return;
    }
    stub.accounts = stub.accounts.filter((a) => a.org_slug !== slug);
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify(buildStatus()),
    });
  });

  return stub;
}
