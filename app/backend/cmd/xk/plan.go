package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"hexokit/internal/buildid"
	"hexokit/internal/gridstore"
	"hexokit/internal/linear"
	"hexokit/internal/settings"
	"hexokit/internal/tmux"
	"hexokit/internal/validate"

	"github.com/spf13/cobra"
)

// Package-level seams keep plan CLI unit tests isolated from real tmux servers,
// ~/.local/state, and the live Linear API.
var (
	planKeyPathFn              = linear.DefaultKeyPath
	planOAuthPathFn            = linear.DefaultOAuthPath
	planAccountsPathFn         func() (string, error)
	planEndpoint               = linear.DefaultEndpoint
	planOAuthAuthorizeURL      = linear.DefaultOAuthAuthorizeURL
	planOAuthTokenURL          = linear.DefaultOAuthTokenURL
	planOpenBrowserFn          = openBrowserURL
	planOAuthClientIDSettingFn = func() string { return settings.Load().LinearOAuthClientID }
	planOriginalTMUXFn         = func() string { return tmux.OriginalTMUX }
	planGetBindingFn           = tmux.GetPlanProject
	planSetBindingFn           = tmux.SetPlanProject
	planClearBindingFn         = tmux.ClearPlanProject
	planListServersFn          = tmux.ListServers
	planLocalIdentityFn        = resolveLocalHostIdentity
	planGridStoreFn            = gridstore.OpenDefaultStore
	planGridMuxManagerFn       = gridstore.NewDefaultMuxManager
)

func openBrowserURL(ctx context.Context, rawURL string) error {
	openCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.CommandContext(openCtx, "open", rawURL)
	default:
		cmd = exec.CommandContext(openCtx, "xdg-open", rawURL)
	}
	return cmd.Run()
}

func planAuthPaths() (keyPath, oauthPath string, err error) {
	keyPath, err = planKeyPathFn()
	if err != nil {
		return "", "", fmt.Errorf("resolve linear key path: %w", err)
	}
	oauthPath, err = planOAuthPathFn()
	if err != nil {
		return "", "", fmt.Errorf("resolve linear oauth path: %w", err)
	}
	return keyPath, oauthPath, nil
}

func planAccountsPath() (string, error) {
	if planAccountsPathFn != nil {
		return planAccountsPathFn()
	}
	// If planOAuthPathFn (or planKeyPathFn) was overridden (such as in unit
	// tests), keep linear-accounts.json in the same directory so tests never
	// touch the real $XDG_STATE_HOME. In production, oauthPath's dir IS the
	// resolved apphome state directory.
	if oauthPath, err := planOAuthPathFn(); err == nil && oauthPath != "" {
		return filepath.Join(filepath.Dir(oauthPath), "linear-accounts.json"), nil
	}
	return linear.DefaultAccountsPath()
}

func planAccountStore() (*linear.AccountStore, error) {
	keyPath, oauthPath, err := planAuthPaths()
	if err != nil {
		return nil, err
	}
	accountsPath, err := planAccountsPath()
	if err != nil {
		return nil, fmt.Errorf("resolve linear accounts path: %w", err)
	}
	return linear.NewAccountStore(
		accountsPath,
		linear.WithLegacyPaths(keyPath, oauthPath),
		linear.WithAccountTokenURL(planOAuthTokenURL),
	), nil
}

func planAccountRouter() (*linear.MultiHostCache, error) {
	store, err := planAccountStore()
	if err != nil {
		return nil, err
	}
	return linear.NewMultiHostCache(
		store,
		linear.WithRouterClientOptions(linear.WithEndpoint(planEndpoint)),
	), nil
}

func validateAccountFlag(raw string) (string, error) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return "", nil
	}
	if msg := validate.ValidateOrgSlug(trimmed); msg != "" {
		return "", usageError(errors.New(msg))
	}
	return trimmed, nil
}

func planClientForProject(ctx context.Context, accountFlag, rawRef string) (string, linear.ProjectRef, linear.RouterClient, error) {
	acct, err := validateAccountFlag(accountFlag)
	if err != nil {
		return "", linear.ProjectRef{}, nil, err
	}
	router, err := planAccountRouter()
	if err != nil {
		return "", linear.ProjectRef{}, nil, err
	}
	return router.ResolveProjectClient(ctx, acct, rawRef)
}

func planClientForIssue(ctx context.Context, accountFlag, issueKeyOrID string) (string, linear.RouterClient, error) {
	acct, err := validateAccountFlag(accountFlag)
	if err != nil {
		return "", nil, err
	}
	router, err := planAccountRouter()
	if err != nil {
		return "", nil, err
	}
	return router.ResolveIssueClient(ctx, acct, issueKeyOrID)
}

func planClientForAccount(accountFlag string) (linear.RouterClient, error) {
	acct, err := validateAccountFlag(accountFlag)
	if err != nil {
		return nil, err
	}
	store, err := planAccountStore()
	if err != nil {
		return nil, err
	}
	if acct != "" {
		return store.ClientFor(acct, linear.WithEndpoint(planEndpoint))
	}
	accounts, _, err := store.ResolveAccounts()
	if err != nil {
		return nil, err
	}
	switch len(accounts) {
	case 0:
		return nil, linear.ErrNoAPIKey
	case 1:
		return accounts[0].NewClient(linear.WithEndpoint(planEndpoint))
	default:
		orgs := make([]string, 0, len(accounts))
		for _, a := range accounts {
			orgs = append(orgs, a.Metadata.OrgSlug)
		}
		return nil, &linear.AmbiguousAccountError{Target: "account", Orgs: orgs}
	}
}

func resolveLinearOAuthClientID(flagVal string) string {
	if v := strings.TrimSpace(flagVal); v != "" {
		return v
	}
	if v := strings.TrimSpace(os.Getenv(linear.EnvOAuthClientID)); v != "" {
		return v
	}
	return strings.TrimSpace(planOAuthClientIDSettingFn())
}

func planUseGrid(workspaceFlag string) bool {
	return buildid.Current().Channel == buildid.ChannelGrid || strings.TrimSpace(workspaceFlag) != ""
}

func resolvePlanWorkspaceTarget(serverFlag, workspaceFlag string, preferBound bool) (string, bool, error) {
	wsTrim := strings.TrimSpace(workspaceFlag)
	srvTrim := strings.TrimSpace(serverFlag)
	if wsTrim != "" && srvTrim != "" && wsTrim != srvTrim {
		return "", true, usageError(fmt.Errorf("--workspace %q and --server/-L %q disagree", wsTrim, srvTrim))
	}
	gridMode := planUseGrid(workspaceFlag)
	if !gridMode {
		return planServer(serverFlag), false, nil
	}
	explicit := wsTrim
	if explicit == "" {
		explicit = srvTrim
	}
	store, err := planGridStoreFn()
	if err != nil {
		return "", true, err
	}
	defer func() { _ = store.Close() }()

	if explicit != "" {
		wsID, err := store.ResolveWorkspaceID(explicit)
		if err != nil {
			return "", true, fmt.Errorf("resolve Grid workspace %q: %w", explicit, err)
		}
		doc, err := store.ReadWorkspace(wsID)
		if err != nil {
			return "", true, err
		}
		return doc.Slug, true, nil
	}

	if sock := strings.TrimSpace(os.Getenv("HEXOMUX_SOCKET")); sock != "" {
		wsIDs, lerr := store.ListWorkspaceIDs()
		if lerr == nil {
			for _, id := range wsIDs {
				doc, rerr := store.ReadWorkspace(id)
				if rerr == nil && doc.MuxID == sock {
					return doc.Slug, true, nil
				}
			}
		}
	}

	if preferBound {
		bindings, err := store.ListPlanBindings()
		if err != nil {
			return "", true, err
		}
		if len(bindings) == 1 {
			for wsSlug := range bindings {
				return wsSlug, true, nil
			}
		}
		if len(bindings) > 1 {
			names := make([]string, 0, len(bindings))
			for wsSlug := range bindings {
				names = append(names, wsSlug)
			}
			sort.Strings(names)
			return "", true, usageError(fmt.Errorf("multiple Grid workspaces have bound plans (%s); pass --workspace <slug>", strings.Join(names, ", ")))
		}
	}

	slugs, err := store.ListUserWorkspaceSlugs()
	if err != nil {
		return "", true, err
	}
	switch len(slugs) {
	case 1:
		return slugs[0], true, nil
	case 0:
		return "", true, errors.New("no Grid workspace found in state.db; create one or pass --workspace <slug>")
	default:
		return "", true, usageError(fmt.Errorf("multiple Grid workspaces exist (%s); pass --workspace <slug>", strings.Join(slugs, ", ")))
	}
}

func planReadBinding(ctx context.Context, workspace string, gridMode bool) (string, error) {
	if !gridMode {
		return planGetBindingFn(ctx, workspace)
	}
	store, err := planGridStoreFn()
	if err != nil {
		return "", err
	}
	defer func() { _ = store.Close() }()
	return store.GetPlanProject(workspace)
}

func planWriteBinding(ctx context.Context, workspace, slug string, gridMode bool) error {
	if !gridMode {
		return planSetBindingFn(ctx, workspace, slug)
	}
	store, err := planGridStoreFn()
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	if err := store.SetPlanProject(workspace, slug); err != nil {
		if errors.Is(err, gridstore.ErrProtected) {
			return fmt.Errorf("workspace %q is protected and cannot be bound to a plan", workspace)
		}
		return err
	}
	return nil
}

func planRemoveBinding(ctx context.Context, workspace string, gridMode bool) error {
	if !gridMode {
		return planClearBindingFn(ctx, workspace)
	}
	store, err := planGridStoreFn()
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	return store.ClearPlanProject(workspace)
}

func planServer(flagVal string) string {
	if s := strings.TrimSpace(flagVal); s != "" {
		return s
	}
	tmuxEnv := planOriginalTMUXFn()
	if tmuxEnv == "" {
		return "default"
	}
	socket := tmuxEnv
	if i := strings.IndexByte(socket, ','); i >= 0 {
		socket = socket[:i]
	}
	if socket == "" {
		return "default"
	}
	return filepath.Base(socket)
}

func planClientWithOptions(extraOpts ...linear.ClientOption) (*linear.Client, error) {
	keyPath, oauthPath, err := planAuthPaths()
	if err != nil {
		return nil, err
	}
	cred, err := linear.ResolveCredential(keyPath, oauthPath)
	if err != nil {
		return nil, err
	}
	opts := append([]linear.ClientOption{linear.WithEndpoint(planEndpoint)}, extraOpts...)
	if cred.Source == linear.AuthSourceOAuth {
		if cred.AccountsPath != "" && cred.OrgSlug != "" {
			store := linear.NewAccountStore(cred.AccountsPath, linear.WithLegacyPaths(keyPath, oauthPath), linear.WithAccountTokenURL(planOAuthTokenURL))
			src := store.NewAccountOAuthTokenSource(cred.OrgSlug)
			return linear.NewClientWithTokenProvider(src, opts...)
		}
		src := linear.NewOAuthTokenSource(oauthPath, linear.WithOAuthTokenURL(planOAuthTokenURL))
		return linear.NewClientWithTokenProvider(src, opts...)
	}
	return linear.NewClientWithCredential(cred, opts...)
}

func resolvePlanTarget(ctx context.Context, argRef, serverFlag, workspaceFlag string) (string, string, bool, error) {
	if parsed := linear.ParseProjectRef(argRef); parsed.SlugID != "" {
		qualified := linear.FormatBindingRef(parsed.OrgSlug, parsed.SlugID)
		target, gridMode, err := resolvePlanWorkspaceTarget(serverFlag, workspaceFlag, true)
		if err != nil {
			if strings.TrimSpace(workspaceFlag) != "" || strings.TrimSpace(serverFlag) != "" {
				return "", "", gridMode, err
			}
			return qualified, "", gridMode, nil
		}
		return qualified, target, gridMode, nil
	}
	target, gridMode, err := resolvePlanWorkspaceTarget(serverFlag, workspaceFlag, true)
	if err != nil {
		return "", "", gridMode, err
	}
	bound, err := planReadBinding(ctx, target, gridMode)
	if err != nil {
		return "", target, gridMode, err
	}
	if bound == "" {
		return "", target, gridMode, fmt.Errorf("no project specified and workspace %q has no bound plan (pass <project-id> or run `xk plan bind <project-id>`)", target)
	}
	return bound, target, gridMode, nil
}

func readTextOrStdin(cmd *cobra.Command, raw string) (string, error) {
	if raw != "-" {
		return raw, nil
	}
	b, err := io.ReadAll(cmd.InOrStdin())
	if err != nil {
		return "", fmt.Errorf("read stdin: %w", err)
	}
	return strings.TrimSpace(string(b)), nil
}

func newPlanCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "plan",
		Short: "Inspect and manage Linear-backed Plan Machine graphs",
	}
	cmd.AddCommand(newPlanAuthCmd())
	cmd.AddCommand(newPlanInitCmd())
	cmd.AddCommand(newPlanListCmd())
	cmd.AddCommand(newPlanBindCmd())
	cmd.AddCommand(newPlanUnbindCmd())
	cmd.AddCommand(newPlanShowCmd())
	cmd.AddCommand(newPlanFrontierCmd())
	cmd.AddCommand(newPlanTickCmd())
	cmd.AddCommand(newPlanInboxCmd())
	cmd.AddCommand(newPlanAnswerCmd())
	cmd.AddCommand(newPlanRejectCmd())
	cmd.AddCommand(newPlanChartCmd())
	cmd.AddCommand(newPlanClearCmd())
	cmd.AddCommand(newPlanResultCmd())
	cmd.AddCommand(newPlanIssueCmd())
	cmd.AddCommand(newPlanProposeCmd())
	cmd.AddCommand(newPlanRetryCmd())
	cmd.AddCommand(newPlanPolicyCmd())
	cmd.AddCommand(newPlanMapCmd())
	return cmd
}

// --- xk plan auth ---

func newPlanAuthCmd() *cobra.Command {
	var asJSON bool
	var verify bool
	var accountFlag string
	cmd := &cobra.Command{
		Use:   "auth",
		Short: "Inspect or manage Linear credentials (multi-account OAuth 2.0 PKCE, env, or 0600 key file)",
		Args:  usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runPlanAuthStatus(cmd, accountFlag, verify, asJSON)
		},
	}
	cmd.Flags().StringVar(&accountFlag, "account", "", "Filter to a connected Linear org slug")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Emit JSON envelope")
	cmd.Flags().BoolVar(&verify, "verify", false, "Verify reachability against Linear viewer API")

	statusCmd := &cobra.Command{
		Use:   "status",
		Short: "Show connected Linear accounts and metadata without printing secrets",
		Args:  usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runPlanAuthStatus(cmd, accountFlag, verify, asJSON)
		},
	}
	statusCmd.Flags().StringVar(&accountFlag, "account", "", "Filter to a connected Linear org slug")
	statusCmd.Flags().BoolVar(&asJSON, "json", false, "Emit JSON envelope")
	statusCmd.Flags().BoolVar(&verify, "verify", false, "Verify reachability against Linear viewer API")

	var (
		loginClientID    string
		loginPort        int
		loginRedirectURI string
		loginNoBrowser   bool
		loginTimeout     time.Duration
		loginJSON        bool
	)
	loginCmd := &cobra.Command{
		Use:   "login",
		Short: "Authenticate with Linear via OAuth 2.0 PKCE loopback browser flow",
		Long: `Authenticate HexoKit with Linear using OAuth 2.0 Authorization Code + PKCE
(S256) over a local loopback callback server and save the resulting Bearer
tokens with mode 0600 in linear-accounts.json (preserving other connected orgs).

Client ID precedence: --client-id > LINEAR_OAUTH_CLIENT_ID > linear.oauth_client_id setting.`,
		Args: usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			sink := newSink(cmd)
			clientID := resolveLinearOAuthClientID(loginClientID)
			if clientID == "" {
				return finishPlanResult(sink, loginJSON, nil, usageError(errors.New(
					"linear OAuth client_id not configured (pass --client-id, set LINEAR_OAUTH_CLIENT_ID, or configure linear.oauth_client_id in ~/.config/hexokit/config.yaml)",
				)))
			}
			keyPath, oauthPath, err := planAuthPaths()
			if err != nil {
				return finishPlanResult(sink, loginJSON, nil, err)
			}
			store, err := planAccountStore()
			if err != nil {
				return finishPlanResult(sink, loginJSON, nil, err)
			}
			loginCtx, cancel := context.WithTimeout(cmd.Context(), loginTimeout)
			defer cancel()

			creds, err := linear.RunOAuthPKCELogin(loginCtx, linear.OAuthLoginConfig{
				ClientID:     clientID,
				AuthorizeURL: planOAuthAuthorizeURL,
				TokenURL:     planOAuthTokenURL,
				Port:         loginPort,
				RedirectURI:  loginRedirectURI,
				OnAuthURL: func(authURL string) error {
					if !loginJSON {
						sink.Notef("Open this URL to authenticate with Linear:\n  %s\n", authURL)
					}
					if !loginNoBrowser {
						if openErr := planOpenBrowserFn(loginCtx, authURL); openErr != nil && !loginJSON {
							sink.Notef("warning: could not launch browser automatically (%v); open the URL above manually\n", openErr)
						}
					}
					return nil
				},
			})
			if err != nil {
				return finishPlanResult(sink, loginJSON, nil, err)
			}

			// Discover viewer + organization metadata to store keyed by org_slug.
			var savedAccount *linear.AccountMetadata
			if client, cerr := linear.NewClientWithCredential(linear.Credential{
				Token:  creds.AccessToken,
				Kind:   linear.AuthKindBearer,
				Source: linear.AuthSourceOAuth,
				OAuth:  &creds,
			}, linear.WithEndpoint(planEndpoint)); cerr == nil {
				if v, verr := client.Viewer(loginCtx); verr == nil && v.Organization != nil && strings.TrimSpace(v.Organization.URLKey) != "" {
					meta, uerr := store.UpsertAccount(linear.AccountEntry{
						OrgID:       v.Organization.ID,
						OrgSlug:     v.Organization.URLKey,
						OrgName:     v.Organization.Name,
						ViewerID:    v.ID,
						ViewerName:  v.Name,
						ViewerEmail: v.Email,
						AuthKind:    linear.AccountAuthKindOAuth,
						OAuth:       &creds,
					})
					if uerr != nil {
						return finishPlanResult(sink, loginJSON, nil, errors.New(linear.RedactSecrets(uerr.Error(), creds.AccessToken, creds.RefreshToken)))
					}
					savedAccount = &meta
				}
			}
			if savedAccount == nil {
				if err := linear.WriteOAuthCredentials(oauthPath, creds); err != nil {
					return finishPlanResult(sink, loginJSON, nil, err)
				}
			}

			accounts, envOverride, _ := store.ListAccounts()
			st := linear.CheckAuthAll(keyPath, oauthPath)
			res := planAuthStatusResult{
				AuthStatus:  st,
				EnvOverride: envOverride,
				Accounts:    accounts,
				Account:     savedAccount,
			}
			if loginJSON {
				return sink.Envelope(res, nil)
			}
			if savedAccount != nil {
				sink.Dataf("saved linear OAuth credentials for %s (%s) to %s\n", savedAccount.OrgSlug, savedAccount.OrgName, store.AccountsPath())
			} else {
				sink.Dataf("saved linear OAuth credentials to %s (active source: %s, kind: %s)\n", oauthPath, st.Source, st.AuthKind)
			}
			return nil
		},
	}
	loginCmd.Flags().StringVar(&loginClientID, "client-id", "", "Linear OAuth 2.0 application client_id (overrides LINEAR_OAUTH_CLIENT_ID and linear.oauth_client_id)")
	loginCmd.Flags().IntVar(&loginPort, "port", 0, "Loopback callback port (default: ephemeral free port)")
	loginCmd.Flags().StringVar(&loginRedirectURI, "redirect-uri", "", "Explicit loopback redirect URI for org apps with a fixed registered callback (e.g. http://127.0.0.1:18492/callback)")
	loginCmd.Flags().BoolVar(&loginNoBrowser, "no-browser", false, "Print the authorization URL without opening a browser")
	loginCmd.Flags().DurationVar(&loginTimeout, "timeout", 3*time.Minute, "Maximum time to wait for the OAuth callback")
	loginCmd.Flags().BoolVar(&loginJSON, "json", false, "Emit JSON envelope")

	var setJSON bool
	var setVerify bool
	var setAccount string
	setCmd := &cobra.Command{
		Use:   "set <api-key | ->",
		Short: "Save a Linear Personal API key (to linear-accounts.json with --verify/--account, or 0600 linear-key offline)",
		Args:  usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			sink := newSink(cmd)
			keyPath, oauthPath, err := planAuthPaths()
			if err != nil {
				return finishPlanResult(sink, setJSON, nil, err)
			}
			store, err := planAccountStore()
			if err != nil {
				return finishPlanResult(sink, setJSON, nil, err)
			}
			acct, err := validateAccountFlag(setAccount)
			if err != nil {
				return finishPlanResult(sink, setJSON, nil, err)
			}
			val, err := readTextOrStdin(cmd, args[0])
			if err != nil {
				return finishPlanResult(sink, setJSON, nil, err)
			}
			if err := linear.ValidateKey(val); err != nil {
				return finishPlanResult(sink, setJSON, nil, usageError(err))
			}

			var savedAccount *linear.AccountMetadata
			if setVerify || acct != "" {
				entry := linear.AccountEntry{
					OrgSlug:  acct,
					AuthKind: linear.AccountAuthKindAPIKey,
					APIKey:   val,
				}
				if setVerify {
					c, cerr := linear.NewClient(val, linear.WithEndpoint(planEndpoint))
					if cerr != nil {
						return finishPlanResult(sink, setJSON, nil, errors.New(linear.RedactSecrets(cerr.Error(), val)))
					}
					v, verr := c.Viewer(cmd.Context())
					if verr != nil {
						return finishPlanResult(sink, setJSON, nil, errors.New(linear.RedactSecrets(verr.Error(), val)))
					}
					entry.ViewerID = v.ID
					entry.ViewerName = v.Name
					entry.ViewerEmail = v.Email
					if v.Organization != nil && strings.TrimSpace(v.Organization.URLKey) != "" {
						discovered := strings.ToLower(strings.TrimSpace(v.Organization.URLKey))
						if acct != "" && acct != discovered {
							return finishPlanResult(sink, setJSON, nil, usageError(fmt.Errorf("API key belongs to Linear org %q, not --account %q", discovered, acct)))
						}
						entry.OrgID = v.Organization.ID
						entry.OrgSlug = discovered
						entry.OrgName = v.Organization.Name
					}
					if entry.OrgSlug == "" {
						return finishPlanResult(sink, setJSON, nil, errors.New("Linear viewer response missing organization urlKey; pass --account <org>"))
					}
				}
				meta, uerr := store.UpsertAccount(entry)
				if uerr != nil {
					return finishPlanResult(sink, setJSON, nil, errors.New(linear.RedactSecrets(uerr.Error(), val)))
				}
				savedAccount = &meta
			} else {
				if err := linear.WriteKey(keyPath, val); err != nil {
					return finishPlanResult(sink, setJSON, nil, usageError(err))
				}
			}

			accounts, envOverride, _ := store.ListAccounts()
			st := linear.CheckAuthAll(keyPath, oauthPath)
			res := planAuthStatusResult{
				AuthStatus:  st,
				EnvOverride: envOverride,
				Accounts:    accounts,
				Account:     savedAccount,
			}
			if setJSON {
				return sink.Envelope(res, nil)
			}
			if savedAccount != nil {
				sink.Dataf("saved linear API key for %s to %s\n", savedAccount.OrgSlug, store.AccountsPath())
			} else {
				sink.Dataf("saved linear key to %s (active source: %s)\n", keyPath, st.Source)
			}
			return nil
		},
	}
	setCmd.Flags().StringVar(&setAccount, "account", "", "Organization slug key for linear-accounts.json")
	setCmd.Flags().BoolVar(&setVerify, "verify", false, "Verify key against Linear viewer API and auto-discover org_slug")
	setCmd.Flags().BoolVar(&setJSON, "json", false, "Emit JSON envelope")

	var clearJSON bool
	var clearAccount string
	clearCmd := &cobra.Command{
		Use:   "clear",
		Short: "Remove stored Linear credentials (one org with --account, or all stored credentials)",
		Args:  usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			sink := newSink(cmd)
			keyPath, oauthPath, err := planAuthPaths()
			if err != nil {
				return finishPlanResult(sink, clearJSON, nil, err)
			}
			store, err := planAccountStore()
			if err != nil {
				return finishPlanResult(sink, clearJSON, nil, err)
			}
			acct, err := validateAccountFlag(clearAccount)
			if err != nil {
				return finishPlanResult(sink, clearJSON, nil, err)
			}
			if acct != "" {
				if err := store.RemoveAccount(acct); err != nil {
					return finishPlanResult(sink, clearJSON, nil, err)
				}
			} else {
				if err := store.ClearAll(); err != nil {
					return finishPlanResult(sink, clearJSON, nil, err)
				}
			}
			accounts, envOverride, _ := store.ListAccounts()
			st := linear.CheckAuthAll(keyPath, oauthPath)
			res := planAuthStatusResult{
				AuthStatus:  st,
				EnvOverride: envOverride,
				Accounts:    accounts,
			}
			if clearJSON {
				return sink.Envelope(res, nil)
			}
			if acct != "" {
				sink.Dataf("removed linear account %s\n", acct)
			} else {
				sink.Dataf("cleared %s, %s, and %s (active source: %s)\n", store.AccountsPath(), oauthPath, keyPath, st.Source)
			}
			return nil
		},
	}
	clearCmd.Flags().StringVar(&clearAccount, "account", "", "Remove only the named Linear org slug from linear-accounts.json")
	clearCmd.Flags().BoolVar(&clearJSON, "json", false, "Emit JSON envelope")

	cmd.AddCommand(statusCmd, loginCmd, setCmd, clearCmd)
	return cmd
}

type planAuthAccountStatus struct {
	linear.AccountMetadata
	Viewer *linear.Viewer `json:"viewer,omitempty"`
}

type planAuthStatusResult struct {
	linear.AuthStatus
	EnvOverride bool                     `json:"env_override,omitempty"`
	Accounts    []linear.AccountMetadata `json:"accounts,omitempty"`
	Account     *linear.AccountMetadata  `json:"account,omitempty"`
	Verified    []planAuthAccountStatus  `json:"verified_accounts,omitempty"`
	Viewer      *linear.Viewer           `json:"viewer,omitempty"`
}

func runPlanAuthStatus(cmd *cobra.Command, accountFlag string, verify, asJSON bool) error {
	sink := newSink(cmd)
	acctFilter, err := validateAccountFlag(accountFlag)
	if err != nil {
		return finishPlanResult(sink, asJSON, nil, err)
	}
	keyPath, oauthPath, err := planAuthPaths()
	if err != nil {
		return finishPlanResult(sink, asJSON, nil, err)
	}
	store, err := planAccountStore()
	if err != nil {
		return finishPlanResult(sink, asJSON, nil, err)
	}

	accounts, envOverride, err := store.ListAccounts()
	if err != nil {
		return finishPlanResult(sink, asJSON, nil, err)
	}
	if acctFilter != "" {
		var filtered []linear.AccountMetadata
		for _, a := range accounts {
			if a.OrgSlug == acctFilter {
				filtered = append(filtered, a)
			}
		}
		if len(filtered) == 0 {
			return finishPlanResult(sink, asJSON, nil, fmt.Errorf("%w: %s", linear.ErrAccountNotFound, acctFilter))
		}
		accounts = filtered
	}

	res := planAuthStatusResult{
		AuthStatus:  linear.CheckAuthAll(keyPath, oauthPath),
		EnvOverride: envOverride,
		Accounts:    accounts,
	}
	if len(accounts) > 0 {
		res.Configured = true
	}

	if verify {
		if len(accounts) == 0 {
			return finishPlanResult(sink, asJSON, res, linear.ErrNoAPIKey)
		}
		verified := make([]planAuthAccountStatus, 0, len(accounts))
		for _, acc := range accounts {
			c, cerr := store.ClientFor(acc.OrgSlug, linear.WithEndpoint(planEndpoint))
			if cerr != nil {
				return finishPlanResult(sink, asJSON, res, cerr)
			}
			v, verr := c.Viewer(cmd.Context())
			if verr != nil {
				return finishPlanResult(sink, asJSON, res, errors.New(linear.RedactSecrets(verr.Error(), store.AuthSecrets()...)))
			}
			verified = append(verified, planAuthAccountStatus{AccountMetadata: acc, Viewer: &v})
		}
		// Refresh metadata in case Viewer triggered an automatic OAuth refresh.
		refreshed, refreshedEnv, rerr := store.ListAccounts()
		if rerr == nil {
			if acctFilter != "" {
				var filt []linear.AccountMetadata
				for _, a := range refreshed {
					if a.OrgSlug == acctFilter {
						filt = append(filt, a)
					}
				}
				res.Accounts = filt
			} else {
				res.Accounts = refreshed
			}
			res.EnvOverride = refreshedEnv
		}
		res.AuthStatus = linear.CheckAuthAll(keyPath, oauthPath)
		res.Verified = verified
		if len(verified) == 1 {
			res.Viewer = verified[0].Viewer
		}
	}

	if asJSON {
		return sink.Envelope(res, nil)
	}
	if len(res.Accounts) == 0 && !res.Configured {
		sink.Dataf("linear auth: not configured (export %s, run `xk plan auth login`, or run `xk plan auth set -`)\n", linear.EnvAPIKey)
		return nil
	}
	if len(res.Accounts) > 1 || (len(res.Accounts) == 1 && res.Accounts[0].Source == linear.AccountSourceAccounts) {
		for idx, acc := range res.Accounts {
			line := fmt.Sprintf("%s (%s, source: %s", acc.OrgSlug, acc.AuthKind, acc.Source)
			if acc.ViewerEmail != "" {
				line += ", " + acc.ViewerEmail
			}
			if acc.ExpiresAt != nil {
				if acc.Expired {
					line += ", expired " + acc.ExpiresAt.Format(time.RFC3339)
				} else {
					line += ", expires " + acc.ExpiresAt.Format(time.RFC3339)
				}
			}
			if acc.HasRefreshToken {
				line += ", auto-refresh"
			}
			line += ")"
			if idx < len(res.Verified) && res.Verified[idx].Viewer != nil {
				v := res.Verified[idx].Viewer
				line += fmt.Sprintf(" [verified: %s <%s>]", v.Name, v.Email)
			}
			sink.Dataf("linear account: %s\n", line)
		}
		return nil
	}
	detail := string(res.Source)
	if res.Source == linear.AuthSourceOAuth {
		parts := []string{"oauth", string(res.AuthKind)}
		if res.ExpiresAt != nil {
			if res.Expired {
				parts = append(parts, "expired "+res.ExpiresAt.Format(time.RFC3339))
			} else {
				parts = append(parts, "expires "+res.ExpiresAt.Format(time.RFC3339))
			}
		}
		if res.HasRefreshToken {
			parts = append(parts, "auto-refresh")
		}
		detail = strings.Join(parts, ", ")
	}
	if res.Viewer != nil {
		sink.Dataf("linear auth: %s (verified: %s <%s>)\n", detail, res.Viewer.Name, res.Viewer.Email)
		return nil
	}
	sink.Dataf("linear auth: %s\n", detail)
	return nil
}

// --- xk plan init ---

func newPlanInitCmd() *cobra.Command {
	var teamKey string
	var accountFlag string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Ensure the Linear team has Needs Input state and kind label group",
		Args:  usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			sink := newSink(cmd)
			client, err := planClientForAccount(accountFlag)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			teams, err := client.ListTeams(cmd.Context())
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			if len(teams) == 0 {
				return finishPlanResult(sink, asJSON, nil, errors.New("no accessible Linear teams found"))
			}
			var target linear.TeamRef
			if strings.TrimSpace(teamKey) == "" {
				if len(teams) > 1 {
					keys := make([]string, 0, len(teams))
					for _, t := range teams {
						keys = append(keys, t.Key)
					}
					return finishPlanResult(sink, asJSON, nil, usageError(fmt.Errorf("multiple Linear teams available (%s); pass --team <KEY>", strings.Join(keys, ", "))))
				}
				target = teams[0]
			} else {
				found := false
				for _, t := range teams {
					if strings.EqualFold(t.Key, teamKey) || t.ID == teamKey {
						target = t
						found = true
						break
					}
				}
				if !found {
					return finishPlanResult(sink, asJSON, nil, fmt.Errorf("Linear team %q not found", teamKey))
				}
			}
			res, err := client.EnsureTeamSchema(cmd.Context(), target.ID)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			if asJSON {
				return sink.Envelope(res, nil)
			}
			sink.Dataf("team %s initialized: created states=%v existed states=%v created labels=%v\n",
				res.TeamKey, res.CreatedStates, res.ExistedStates, res.CreatedLabels)
			return nil
		},
	}
	cmd.Flags().StringVar(&teamKey, "team", "", "Linear team key (e.g. SHL); auto-selected when only one team exists")
	cmd.Flags().StringVar(&accountFlag, "account", "", "Target connected Linear org slug")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Emit JSON envelope")
	return cmd
}

// --- xk plan list ---

type planListRow struct {
	linear.ProjectSummary
	BoundWorkspaces []string `json:"bound_workspaces,omitempty"`
}

func newPlanListCmd() *cobra.Command {
	var accountFlag string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List accessible Linear projects across connected orgs and their bound HexoKit workspaces",
		Args:  usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			sink := newSink(cmd)
			acct, err := validateAccountFlag(accountFlag)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			router, err := planAccountRouter()
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			var projects []linear.ProjectSummary
			if acct != "" {
				c, cerr := router.ClientForAccount(acct)
				if cerr != nil {
					return finishPlanResult(sink, asJSON, nil, cerr)
				}
				projects, err = c.ListProjects(cmd.Context())
				if err != nil {
					return finishPlanResult(sink, asJSON, nil, err)
				}
				store, serr := planAccountStore()
				if serr == nil {
					if acc, rerr := store.ResolveAccount(acct); rerr == nil && acc.Metadata.Source == linear.AccountSourceAccounts {
						for i := range projects {
							projects[i].OrgSlug = acc.Metadata.OrgSlug
							projects[i].OrgName = acc.Metadata.OrgName
						}
					}
				}
			} else {
				res, lerr := router.ListProjectsAll(cmd.Context())
				for aKey, aErr := range res.Errors {
					if !asJSON {
						sink.Notef("warning: account %s failed: %v\n", aKey, aErr)
					}
				}
				if lerr != nil {
					return finishPlanResult(sink, asJSON, nil, lerr)
				}
				projects = res.Projects
			}
			bindings := collectWorkspaceBindings(cmd.Context())
			rows := make([]planListRow, 0, len(projects))
			hasOrgCol := false
			for _, p := range projects {
				if p.OrgSlug != "" {
					hasOrgCol = true
				}
				rows = append(rows, planListRow{
					ProjectSummary:  p,
					BoundWorkspaces: bindings[p.SlugID],
				})
			}
			if asJSON {
				return sink.Envelope(rows, nil)
			}
			if len(rows) == 0 {
				sink.Dataf("no Linear projects found\n")
				return nil
			}
			tw := tabwriter.NewWriter(sink.data, 0, 2, 2, ' ', 0)
			if hasOrgCol {
				fmt.Fprintln(tw, "ORG\tSLUG\tSTATE\tWORKSPACE\tNAME")
			} else {
				fmt.Fprintln(tw, "SLUG\tSTATE\tWORKSPACE\tNAME")
			}
			for _, r := range rows {
				ws := "-"
				if len(r.BoundWorkspaces) > 0 {
					ws = strings.Join(r.BoundWorkspaces, ",")
				}
				if hasOrgCol {
					org := r.OrgSlug
					if org == "" {
						org = "-"
					}
					fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", org, r.SlugID, r.State, ws, r.Name)
				} else {
					fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", r.SlugID, r.State, ws, r.Name)
				}
			}
			_ = tw.Flush()
			return nil
		},
	}
	cmd.Flags().StringVar(&accountFlag, "account", "", "Filter to a connected Linear org slug")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Emit JSON envelope")
	return cmd
}

func collectWorkspaceBindings(ctx context.Context) map[string][]string {
	out := make(map[string][]string)
	if buildid.Current().Channel == buildid.ChannelGrid {
		store, err := planGridStoreFn()
		if err != nil {
			return out
		}
		defer func() { _ = store.Close() }()
		bindings, err := store.ListPlanBindings()
		if err != nil {
			return out
		}
		for wsSlug, raw := range bindings {
			slug := linear.ExtractProjectSlug(raw)
			if slug != "" {
				out[slug] = append(out[slug], wsSlug)
			}
		}
		for k := range out {
			sort.Strings(out[k])
		}
		return out
	}
	servers, err := planListServersFn(ctx)
	if err != nil {
		return out
	}
	for _, s := range servers {
		if raw, err := planGetBindingFn(ctx, s); err == nil && raw != "" {
			if slug := linear.ExtractProjectSlug(raw); slug != "" {
				out[slug] = append(out[slug], s)
			}
		}
	}
	return out
}

// --- xk plan bind / unbind ---

// stampPlanOwnerHost updates Linear ## Policy owner_host via the daemon when
// available (sharing its per-project content lock and cache invalidation),
// falling back to a direct Linear write when no daemon can take the write.
func stampPlanOwnerHost(ctx context.Context, client linear.RouterClient, proj linear.Project, ownerHost, accountKey string) error {
	patch := linear.PolicyPatch{OwnerHost: &ownerHost}
	var rec planPolicyCLIReceipt
	err := postPlanDaemon(ctx, planDaemonPath("/api/plans/"+url.PathEscape(proj.SlugID)+"/policy", accountKey), patch, &rec)
	if !errors.Is(err, errNoPlanDaemon) {
		return err
	}
	updated := linear.UpdateProjectPolicy(proj.Content, patch)
	return client.UpdateProjectContent(ctx, proj.ID, updated)
}

func newPlanBindCmd() *cobra.Command {
	var serverFlag string
	var workspaceFlag string
	var accountFlag string
	var takeover bool
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "bind <project-id-or-url>",
		Short: "Bind a HexoKit workspace to a Linear Project",
		Args:  usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			sink := newSink(cmd)
			parsed := linear.ParseProjectRef(args[0])
			slug := parsed.SlugID
			if slug == "" {
				return finishPlanResult(sink, asJSON, nil, usageError(errors.New("project id or URL must not be empty")))
			}
			server, gridMode, err := resolvePlanWorkspaceTarget(serverFlag, workspaceFlag, false)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			if gridMode {
				if gStore, gErr := planGridStoreFn(); gErr == nil {
					wsID, rErr := gStore.ResolveWorkspaceID(server)
					if rErr == nil {
						if doc, dErr := gStore.ReadWorkspace(wsID); dErr == nil && doc.Protected {
							_ = gStore.Close()
							return finishPlanResult(sink, asJSON, nil, fmt.Errorf("workspace %q is protected and cannot be bound to a plan", server))
						}
					}
					_ = gStore.Close()
				}
			}
			// Verify the project exists, enforce single-owner fencing, and
			// stamp owner_host when Linear auth is configured.
			projectName := ""
			ownerHost := ""
			previousOwner := ""
			transferred := false
			bindTarget := linear.FormatBindingRef(parsed.OrgSlug, slug)
			var orgSlug string

			router, rErr := planAccountRouter()
			if rErr == nil {
				acct, err := validateAccountFlag(accountFlag)
				if err != nil {
					return finishPlanResult(sink, asJSON, nil, err)
				}
				accountKey, ref, client, err := router.ResolveProjectClient(cmd.Context(), acct, args[0])
				if err == nil {
					p, perr := client.GetProject(cmd.Context(), ref.SlugID)
					if perr != nil {
						return finishPlanResult(sink, asJSON, nil, perr)
					}
					if p.SlugID != "" {
						slug = p.SlugID
					}
					projectName = p.Name
					bindTarget = router.BindingTargetForAccount(accountKey, slug)
					if accountKey != linear.EnvAccountSlug && accountKey != linear.LegacyOAuthAccountSlug && accountKey != linear.LegacyKeyAccountSlug {
						orgSlug = accountKey
					}

					selfID := planLocalIdentityFn(cmd.Context())
					selfHost := selfID.ownerHostName()
					currentOwner := strings.TrimSpace(p.Policy.OwnerHost)
					if currentOwner != "" && !selfID.matchesOwnerHost(currentOwner) {
						if !takeover {
							return finishPlanResult(sink, asJSON, nil, fmt.Errorf(
								"plan %s is owned by host %q (this host: %q); pass --takeover to transfer ownership",
								slug, currentOwner, selfHost,
							))
						}
						if selfHost != "" {
							if err := stampPlanOwnerHost(cmd.Context(), client, p, selfHost, accountKey); err != nil {
								return finishPlanResult(sink, asJSON, nil, err)
							}
							ownerHost = selfHost
							previousOwner = currentOwner
							transferred = true
						}
					} else if selfHost != "" {
						if currentOwner == "" || !strings.EqualFold(currentOwner, selfHost) {
							if err := stampPlanOwnerHost(cmd.Context(), client, p, selfHost, accountKey); err != nil {
								return finishPlanResult(sink, asJSON, nil, err)
							}
						}
						ownerHost = selfHost
					}
				} else if errors.Is(err, linear.ErrNoAPIKey) {
					sink.Notef("note: Linear auth not configured — bound locally without stamping owner_host\n")
				} else {
					return finishPlanResult(sink, asJSON, nil, err)
				}
			} else {
				return finishPlanResult(sink, asJSON, nil, rErr)
			}
			if err := planWriteBinding(cmd.Context(), server, bindTarget, gridMode); err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			receipt := map[string]any{
				"workspace":    server,
				"project_slug": slug,
				"project_name": projectName,
			}
			if orgSlug != "" {
				receipt["org_slug"] = orgSlug
			}
			if gridMode {
				receipt["store"] = "grid_sqlite"
			} else {
				receipt["option"] = tmux.PlanProjectOption
			}
			if ownerHost != "" {
				receipt["owner_host"] = ownerHost
			}
			if previousOwner != "" {
				receipt["previous_owner"] = previousOwner
			}
			if transferred {
				receipt["takeover"] = true
			}
			if asJSON {
				return sink.Envelope(receipt, nil)
			}
			ownerNote := ""
			if transferred {
				ownerNote = fmt.Sprintf(" [owner_host=%s, transferred from %s]", ownerHost, previousOwner)
			} else if ownerHost != "" {
				ownerNote = fmt.Sprintf(" [owner_host=%s]", ownerHost)
			}
			if projectName != "" {
				sink.Dataf("bound workspace %s -> %s (%s)%s\n", server, bindTarget, projectName, ownerNote)
			} else {
				sink.Dataf("bound workspace %s -> %s%s\n", server, bindTarget, ownerNote)
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&serverFlag, "server", "L", "", "Target tmux workspace server or Grid workspace (default: current workspace)")
	cmd.Flags().StringVar(&workspaceFlag, "workspace", "", "Target Grid workspace (slug or ws_id)")
	cmd.Flags().StringVar(&accountFlag, "account", "", "Target connected Linear org slug")
	cmd.Flags().BoolVar(&takeover, "takeover", false, "Transfer Linear ## Policy owner_host from another host to this host")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Emit JSON envelope")
	return cmd
}

func hasOtherBoundWorkspace(bindings map[string][]string, excluded string, refs ...string) bool {
	for _, ref := range refs {
		if ref == "" {
			continue
		}
		for _, ws := range bindings[ref] {
			if ws != excluded {
				return true
			}
		}
	}
	return false
}

func newPlanUnbindCmd() *cobra.Command {
	var serverFlag string
	var workspaceFlag string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "unbind",
		Short: "Clear the Plan Machine project binding on the target workspace",
		Args:  usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			sink := newSink(cmd)
			server, gridMode, err := resolvePlanWorkspaceTarget(serverFlag, workspaceFlag, true)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			prevSlug, _ := planReadBinding(cmd.Context(), server, gridMode)
			if err := planRemoveBinding(cmd.Context(), server, gridMode); err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}

			ownerCleared := false
			warnMsg := ""
			if prevSlug != "" {
				barePrev := linear.ExtractProjectSlug(prevSlug)
				bindings := collectWorkspaceBindings(cmd.Context())
				if !hasOtherBoundWorkspace(bindings, server, barePrev) {
					if accountKey, ref, client, err := planClientForProject(cmd.Context(), "", prevSlug); err == nil {
						proj, gErr := client.GetProject(cmd.Context(), ref.SlugID)
						if gErr != nil {
							warnMsg = fmt.Sprintf("could not check owner_host in Linear: %v", gErr)
						} else if !hasOtherBoundWorkspace(bindings, server, proj.SlugID, proj.ID) {
							selfID := planLocalIdentityFn(cmd.Context())
							if proj.Policy.OwnerHost != "" && selfID.matchesOwnerHost(proj.Policy.OwnerHost) {
								if sErr := stampPlanOwnerHost(cmd.Context(), client, proj, "", accountKey); sErr != nil {
									warnMsg = fmt.Sprintf("could not clear owner_host in Linear: %v", sErr)
								} else {
									ownerCleared = true
								}
							}
						}
					}
				}
			}
			if warnMsg != "" {
				sink.Notef("warning: %s\n", warnMsg)
			}

			if asJSON {
				rec := map[string]any{
					"workspace":          server,
					"unbound":            true,
					"owner_host_cleared": ownerCleared,
				}
				if prevSlug != "" {
					rec["project_slug"] = prevSlug
				}
				if warnMsg != "" {
					rec["warning"] = warnMsg
				}
				return sink.Envelope(rec, nil)
			}
			if ownerCleared {
				sink.Dataf("unbound workspace %s (cleared owner_host)\n", server)
			} else {
				sink.Dataf("unbound workspace %s\n", server)
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&serverFlag, "server", "L", "", "Target tmux workspace server or Grid workspace (default: current workspace)")
	cmd.Flags().StringVar(&workspaceFlag, "workspace", "", "Target Grid workspace (slug or ws_id)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Emit JSON envelope")
	return cmd
}

// --- xk plan show ---

type planShowResult struct {
	Workspace string                 `json:"workspace,omitempty"`
	Frontier  linear.FrontierSummary `json:"frontier"`
}

func newPlanShowCmd() *cobra.Command {
	var serverFlag string
	var workspaceFlag string
	var accountFlag string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "show [<project-id-or-url>]",
		Short: "Show a Linear plan's policy and computed state-machine buckets",
		Args:  usageArgs(cobra.MaximumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			sink := newSink(cmd)
			argRef := ""
			if len(args) == 1 {
				argRef = args[0]
			}
			slug, server, _, err := resolvePlanTarget(cmd.Context(), argRef, serverFlag, workspaceFlag)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			_, ref, client, err := planClientForProject(cmd.Context(), accountFlag, slug)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			g, err := client.GetProjectGraph(cmd.Context(), ref.SlugID)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			f := linear.ComputeFrontier(g)
			res := planShowResult{Workspace: server, Frontier: f}
			if asJSON {
				return sink.Envelope(res, nil)
			}
			renderPlanShow(sink, f)
			return nil
		},
	}
	cmd.Flags().StringVarP(&serverFlag, "server", "L", "", "Target tmux workspace server or Grid workspace for default bound plan")
	cmd.Flags().StringVar(&workspaceFlag, "workspace", "", "Target Grid workspace (slug or ws_id)")
	cmd.Flags().StringVar(&accountFlag, "account", "", "Target connected Linear org slug")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Emit JSON envelope")
	return cmd
}

func renderPlanShow(sink outputSink, f linear.FrontierSummary) {
	p := f.Project
	sink.Dataf("%s (%s) — %s\n", p.Name, p.SlugID, p.URL)
	sink.Dataf("Policy: authority=%s · merge_mode=%s · review_cap=%d", p.Policy.Authority, p.Policy.MergeMode, p.Policy.ReviewCap)
	if p.Policy.DefaultRepo != "" {
		sink.Dataf(" · default_repo=%s", p.Policy.DefaultRepo)
	}
	if p.Policy.OwnerHost != "" {
		sink.Dataf(" · owner_host=%s", p.Policy.OwnerHost)
	}
	if p.Policy.BaseBranch != "" {
		sink.Dataf(" · base_branch=%s", p.Policy.BaseBranch)
	}
	sink.Dataf("\n")
	if f.PlanComplete {
		sink.Dataf("Status: PLAN COMPLETE (%d done)\n", len(f.Done))
	} else if f.HITLQuiescent {
		sink.Dataf("Status: HITL QUIESCENT (%d waiting on human · 0 AI running)\n", len(f.HumanFrontier))
	} else {
		sink.Dataf("Status: %d AI ready · %d running · %d in review · %d needs you · %d blocked · %d done\n",
			len(f.AIFrontier), len(f.Running), len(f.InReview), len(f.HumanFrontier), len(f.Blocked), len(f.Done))
	}

	printBucket := func(label string, items []linear.ClassifiedIssue) {
		if len(items) == 0 {
			return
		}
		sink.Dataf("\n%s (%d):\n", label, len(items))
		for _, ci := range items {
			extra := ""
			if ci.UnlockCount > 0 {
				extra = fmt.Sprintf(" [unlocks %d]", ci.UnlockCount)
			}
			if ci.Explanation.Why != "" && label != "DONE" && label != "CONTAINERS (PARENT ISSUES)" {
				extra += " — " + ci.Explanation.Why
				if ci.Explanation.NextToRun != "" && ci.Explanation.NextToRun != "none (terminal)" {
					extra += " (next: " + ci.Explanation.NextToRun + ")"
				}
			} else if ci.Reason != "" && (label == "NEEDS YOU (HUMAN FRONTIER)" || label == "BLOCKED") {
				extra += " — " + ci.Reason
			}
			sink.Dataf("  %-8s %-10s %s%s\n", ci.Issue.Identifier, optionalColumn(ci.Issue.Kind), ci.Issue.Title, extra)
		}
	}

	printBucket("NEEDS YOU (HUMAN FRONTIER)", f.HumanFrontier)
	printBucket("AI READY (DISPATCHABLE)", f.AIFrontier)
	printBucket("RUNNING", f.Running)
	printBucket("IN REVIEW", f.InReview)
	printBucket("BLOCKED", f.Blocked)
	printBucket("BACKLOG", f.Backlog)
	printBucket("CONTAINERS (PARENT ISSUES)", f.Containers)
	printBucket("DONE", f.Done)
}

// --- xk plan frontier ---

type planFrontierResult struct {
	ProjectSlug   string                   `json:"project_slug"`
	ProjectName   string                   `json:"project_name"`
	HITLQuiescent bool                     `json:"hitl_quiescent"`
	PlanComplete  bool                     `json:"plan_complete"`
	HumanFrontier []linear.ClassifiedIssue `json:"human_frontier"`
	AIFrontier    []linear.ClassifiedIssue `json:"ai_frontier"`
}

func newPlanFrontierCmd() *cobra.Command {
	var serverFlag string
	var workspaceFlag string
	var accountFlag string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "frontier [<project-id-or-url>]",
		Short: "List the Human Frontier (HITLs) and AI Frontier (dispatchable now)",
		Args:  usageArgs(cobra.MaximumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			sink := newSink(cmd)
			argRef := ""
			if len(args) == 1 {
				argRef = args[0]
			}
			slug, _, _, err := resolvePlanTarget(cmd.Context(), argRef, serverFlag, workspaceFlag)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			_, ref, client, err := planClientForProject(cmd.Context(), accountFlag, slug)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			g, err := client.GetProjectGraph(cmd.Context(), ref.SlugID)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			f := linear.ComputeFrontier(g)
			res := planFrontierResult{
				ProjectSlug:   f.Project.SlugID,
				ProjectName:   f.Project.Name,
				HITLQuiescent: f.HITLQuiescent,
				PlanComplete:  f.PlanComplete,
				HumanFrontier: f.HumanFrontier,
				AIFrontier:    f.AIFrontier,
			}
			if asJSON {
				return sink.Envelope(res, nil)
			}
			sink.Dataf("Human Frontier (%d):\n", len(f.HumanFrontier))
			for _, ci := range f.HumanFrontier {
				sink.Dataf("  %-8s [unlocks %d] %-10s %s — %s (next: %s)\n", ci.Issue.Identifier, ci.UnlockCount, optionalColumn(ci.Issue.Kind), ci.Issue.Title, ci.Explanation.Why, ci.Explanation.NextToRun)
			}
			sink.Dataf("AI Frontier (%d):\n", len(f.AIFrontier))
			for _, ci := range f.AIFrontier {
				sink.Dataf("  %-8s [unlocks %d] %-10s %s — %s (next: %s)\n", ci.Issue.Identifier, ci.UnlockCount, optionalColumn(ci.Issue.Kind), ci.Issue.Title, ci.Explanation.Why, ci.Explanation.NextToRun)
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&serverFlag, "server", "L", "", "Target tmux workspace server or Grid workspace for default bound plan")
	cmd.Flags().StringVar(&workspaceFlag, "workspace", "", "Target Grid workspace (slug or ws_id)")
	cmd.Flags().StringVar(&accountFlag, "account", "", "Target connected Linear org slug")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Emit JSON envelope")
	return cmd
}

// --- xk plan result ---

func newPlanResultCmd() *cobra.Command {
	var accountFlag string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "result <issue-key> <summary | ->",
		Short: "Post a canonical `## Result` handoff comment on an issue",
		Args:  usageArgs(cobra.ExactArgs(2)),
		RunE: func(cmd *cobra.Command, args []string) error {
			sink := newSink(cmd)
			text, err := readTextOrStdin(cmd, args[1])
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			if strings.TrimSpace(text) == "" {
				return finishPlanResult(sink, asJSON, nil, usageError(errors.New("result summary must not be empty")))
			}
			_, client, err := planClientForIssue(cmd.Context(), accountFlag, args[0])
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			iss, err := client.GetIssue(cmd.Context(), args[0])
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			body := linear.FormatResultComment(text)
			cm, err := client.CreateComment(cmd.Context(), iss.ID, body)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			// Wake the current workspace's operator loop if it is bound to a plan,
			// so finishing a research/prototype ## Result immediately triggers the next tick.
			if srv, gridMode, werr := resolvePlanWorkspaceTarget("", "", true); werr == nil && srv != "" {
				if slug, bErr := planReadBinding(cmd.Context(), srv, gridMode); bErr == nil && slug != "" {
					wakeWorkspacePlanLoop(srv, "plan-result:"+iss.Identifier)
				}
			}
			if asJSON {
				return sink.Envelope(map[string]any{
					"issue":      iss.Identifier,
					"comment_id": cm.ID,
					"body":       cm.Body,
				}, nil)
			}
			sink.Dataf("recorded ## Result on %s (comment %s)\n", iss.Identifier, cm.ID)
			return nil
		},
	}
	cmd.Flags().StringVar(&accountFlag, "account", "", "Target connected Linear org slug")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Emit JSON envelope")
	return cmd
}

// --- xk plan issue ---

func newPlanIssueCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "issue",
		Short: "Inspect and mutate individual plan issues and blocks edges",
	}
	cmd.AddCommand(newPlanIssueShowCmd())
	cmd.AddCommand(newPlanIssueCreateCmd())
	cmd.AddCommand(newPlanIssueStateCmd())
	cmd.AddCommand(newPlanIssueCommentCmd())
	cmd.AddCommand(newPlanIssueBlockCmd())
	cmd.AddCommand(newPlanIssueUnblockCmd())
	return cmd
}

func newPlanIssueShowCmd() *cobra.Command {
	var accountFlag string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "show <issue-key>",
		Short: "Show details, edges, and ## Result for one issue",
		Args:  usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			sink := newSink(cmd)
			_, client, err := planClientForIssue(cmd.Context(), accountFlag, args[0])
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			iss, err := client.GetIssue(cmd.Context(), args[0])
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			if asJSON {
				return sink.Envelope(iss, nil)
			}
			sink.Dataf("%s [%s] (%s · %s) — %s\n", iss.Identifier, iss.StateName, optionalColumn(iss.Kind), optionalColumn(iss.Repo), iss.Title)
			sink.Dataf("URL: %s\n", iss.URL)
			if iss.ParentKey != "" {
				sink.Dataf("Parent: %s\n", iss.ParentKey)
			}
			if len(iss.BlockedBy) > 0 {
				sink.Dataf("Blocked by: %s\n", strings.Join(iss.BlockedBy, ", "))
			}
			if len(iss.Blocks) > 0 {
				sink.Dataf("Blocks: %s\n", strings.Join(iss.Blocks, ", "))
			}
			if iss.Result != nil {
				sink.Dataf("\n%s\n", iss.Result.Body)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&accountFlag, "account", "", "Target connected Linear org slug")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Emit JSON envelope")
	return cmd
}

func newPlanIssueCreateCmd() *cobra.Command {
	var title, kind, repo, state, parentKey, desc, serverFlag, workspaceFlag, accountFlag string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "create [<project-id-or-url>]",
		Short: "Create a plan issue (or sub-issue) in a Linear Project",
		Args:  usageArgs(cobra.MaximumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			sink := newSink(cmd)
			if strings.TrimSpace(title) == "" {
				return finishPlanResult(sink, asJSON, nil, usageError(errors.New("--title is required")))
			}
			argRef := ""
			if len(args) == 1 {
				argRef = args[0]
			}
			slug, _, _, err := resolvePlanTarget(cmd.Context(), argRef, serverFlag, workspaceFlag)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			_, ref, client, err := planClientForProject(cmd.Context(), accountFlag, slug)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			proj, err := client.GetProject(cmd.Context(), ref.SlugID)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			if len(proj.Teams) == 0 {
				return finishPlanResult(sink, asJSON, nil, fmt.Errorf("project %s has no associated team", proj.SlugID))
			}
			teamID := proj.Teams[0].ID
			schema, err := client.GetTeamSchema(cmd.Context(), teamID)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}

			in := linear.CreateIssueInput{
				TeamID:      teamID,
				ProjectID:   proj.ID,
				Title:       strings.TrimSpace(title),
				Description: desc,
			}
			if state == "" {
				state = linear.StateBacklog
			}
			if stID, ok := schema.FindStateID(state); ok {
				in.StateID = stID
			} else {
				return finishPlanResult(sink, asJSON, nil, fmt.Errorf("workflow state %q not found on team %s", state, schema.TeamKey))
			}
			if kind != "" {
				if lID, ok := schema.FindGroupedLabelID("kind", kind); ok {
					in.LabelIDs = append(in.LabelIDs, lID)
				} else {
					return finishPlanResult(sink, asJSON, nil, fmt.Errorf("label kind:%s not found on team %s (run `xk plan init`)", kind, schema.TeamKey))
				}
			}
			if repo != "" {
				if lID, ok := schema.FindGroupedLabelID("repo", repo); ok {
					in.LabelIDs = append(in.LabelIDs, lID)
				} else {
					return finishPlanResult(sink, asJSON, nil, fmt.Errorf("label repo:%s not found on team %s", repo, schema.TeamKey))
				}
			}
			if parentKey != "" {
				parent, err := client.GetIssue(cmd.Context(), parentKey)
				if err != nil {
					return finishPlanResult(sink, asJSON, nil, fmt.Errorf("resolve parent %s: %w", parentKey, err))
				}
				in.ParentID = parent.ID
			}

			created, err := client.CreateIssue(cmd.Context(), in)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			if asJSON {
				return sink.Envelope(created, nil)
			}
			sink.Dataf("created %s [%s] — %s (%s)\n", created.Identifier, created.StateName, created.Title, created.URL)
			return nil
		},
	}
	cmd.Flags().StringVar(&title, "title", "", "Issue title (required)")
	cmd.Flags().StringVar(&kind, "kind", "", "Plan kind label (build|research|prototype|decision|gate)")
	cmd.Flags().StringVar(&repo, "repo", "", "Target hop repo label (e.g. hexokit)")
	cmd.Flags().StringVar(&state, "state", linear.StateBacklog, "Initial workflow state (default: Backlog)")
	cmd.Flags().StringVar(&parentKey, "parent", "", "Optional parent issue key (for multi-PR sub-issues)")
	cmd.Flags().StringVar(&desc, "desc", "", "Issue Markdown description")
	cmd.Flags().StringVarP(&serverFlag, "server", "L", "", "Target tmux workspace server or Grid workspace for default bound plan")
	cmd.Flags().StringVar(&workspaceFlag, "workspace", "", "Target Grid workspace (slug or ws_id)")
	cmd.Flags().StringVar(&accountFlag, "account", "", "Target connected Linear org slug")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Emit JSON envelope")
	return cmd
}

func newPlanIssueStateCmd() *cobra.Command {
	var accountFlag string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "state <issue-key> <state-name>",
		Short: "Transition an issue to a Linear workflow state",
		Args:  usageArgs(cobra.ExactArgs(2)),
		RunE: func(cmd *cobra.Command, args []string) error {
			sink := newSink(cmd)
			_, client, err := planClientForIssue(cmd.Context(), accountFlag, args[0])
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			iss, err := client.GetIssue(cmd.Context(), args[0])
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			schema, err := client.GetTeamSchema(cmd.Context(), iss.TeamID)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			stID, ok := schema.FindStateID(args[1])
			if !ok {
				return finishPlanResult(sink, asJSON, nil, fmt.Errorf("workflow state %q not found on team %s", args[1], schema.TeamKey))
			}
			updated, err := client.UpdateIssueState(cmd.Context(), iss.ID, stID)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			if asJSON {
				return sink.Envelope(updated, nil)
			}
			sink.Dataf("%s -> %s\n", updated.Identifier, updated.StateName)
			return nil
		},
	}
	cmd.Flags().StringVar(&accountFlag, "account", "", "Target connected Linear org slug")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Emit JSON envelope")
	return cmd
}

func newPlanIssueCommentCmd() *cobra.Command {
	var accountFlag string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "comment <issue-key> <text | ->",
		Short: "Post a comment on an issue",
		Args:  usageArgs(cobra.ExactArgs(2)),
		RunE: func(cmd *cobra.Command, args []string) error {
			sink := newSink(cmd)
			text, err := readTextOrStdin(cmd, args[1])
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			if strings.TrimSpace(text) == "" {
				return finishPlanResult(sink, asJSON, nil, usageError(errors.New("comment text must not be empty")))
			}
			_, client, err := planClientForIssue(cmd.Context(), accountFlag, args[0])
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			iss, err := client.GetIssue(cmd.Context(), args[0])
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			cm, err := client.CreateComment(cmd.Context(), iss.ID, text)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			if asJSON {
				return sink.Envelope(map[string]any{
					"issue":      iss.Identifier,
					"comment_id": cm.ID,
				}, nil)
			}
			sink.Dataf("commented on %s (%s)\n", iss.Identifier, cm.ID)
			return nil
		},
	}
	cmd.Flags().StringVar(&accountFlag, "account", "", "Target connected Linear org slug")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Emit JSON envelope")
	return cmd
}

func newPlanIssueBlockCmd() *cobra.Command {
	var accountFlag string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "block <blocker-key> <blocked-key>",
		Short: "Add a `blocks` dependency edge from blocker to blocked",
		Args:  usageArgs(cobra.ExactArgs(2)),
		RunE: func(cmd *cobra.Command, args []string) error {
			sink := newSink(cmd)
			_, client, err := planClientForIssue(cmd.Context(), accountFlag, args[0])
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			src, err := client.GetIssue(cmd.Context(), args[0])
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			dst, err := client.GetIssue(cmd.Context(), args[1])
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			relID, err := client.CreateBlockRelation(cmd.Context(), src.ID, dst.ID)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			if asJSON {
				return sink.Envelope(map[string]any{
					"relation_id": relID,
					"blocker":     src.Identifier,
					"blocked":     dst.Identifier,
				}, nil)
			}
			sink.Dataf("%s blocks %s\n", src.Identifier, dst.Identifier)
			return nil
		},
	}
	cmd.Flags().StringVar(&accountFlag, "account", "", "Target connected Linear org slug")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Emit JSON envelope")
	return cmd
}

func newPlanIssueUnblockCmd() *cobra.Command {
	var accountFlag string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "unblock <blocker-key> <blocked-key>",
		Short: "Remove a `blocks` dependency edge between two issues",
		Args:  usageArgs(cobra.ExactArgs(2)),
		RunE: func(cmd *cobra.Command, args []string) error {
			sink := newSink(cmd)
			_, client, err := planClientForIssue(cmd.Context(), accountFlag, args[0])
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			src, err := client.GetIssue(cmd.Context(), args[0])
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			targetKey := strings.ToUpper(strings.TrimSpace(args[1]))
			var relID string
			for _, rel := range src.BlockRelationIDs {
				if strings.EqualFold(rel.TargetKey, targetKey) {
					relID = rel.ID
					break
				}
			}
			if relID == "" {
				return finishPlanResult(sink, asJSON, nil, fmt.Errorf("no blocks edge found from %s to %s", src.Identifier, targetKey))
			}
			if err := client.DeleteRelation(cmd.Context(), relID); err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			if asJSON {
				return sink.Envelope(map[string]any{
					"removed":     true,
					"relation_id": relID,
					"blocker":     src.Identifier,
					"blocked":     targetKey,
				}, nil)
			}
			sink.Dataf("removed blocks edge %s -> %s\n", src.Identifier, targetKey)
			return nil
		},
	}
	cmd.Flags().StringVar(&accountFlag, "account", "", "Target connected Linear org slug")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Emit JSON envelope")
	return cmd
}

// --- xk plan map update ---

func newPlanMapCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "map",
		Short: "Maintain the Linear Project Overview Map (Project.content)",
	}
	var decisionKey, gist, serverFlag, workspaceFlag, accountFlag string
	var asJSON bool
	updateCmd := &cobra.Command{
		Use:   "update [<project-id-or-url>]",
		Short: "Append or update a decision bullet under ## Decisions So Far",
		Args:  usageArgs(cobra.MaximumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			sink := newSink(cmd)
			if strings.TrimSpace(decisionKey) == "" || strings.TrimSpace(gist) == "" {
				return finishPlanResult(sink, asJSON, nil, usageError(errors.New("--decision and --gist are required")))
			}
			argRef := ""
			if len(args) == 1 {
				argRef = args[0]
			}
			slug, _, _, err := resolvePlanTarget(cmd.Context(), argRef, serverFlag, workspaceFlag)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			_, ref, client, err := planClientForProject(cmd.Context(), accountFlag, slug)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			proj, err := client.GetProject(cmd.Context(), ref.SlugID)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			iss, err := client.GetIssue(cmd.Context(), decisionKey)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			updated := linear.AppendDecisionToMap(proj.Content, iss.Identifier, iss.Title, iss.URL, gist)
			if err := client.UpdateProjectContent(cmd.Context(), proj.ID, updated); err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			if asJSON {
				return sink.Envelope(map[string]any{
					"project_slug": proj.SlugID,
					"decision":     iss.Identifier,
					"updated":      true,
				}, nil)
			}
			sink.Dataf("updated ## Decisions So Far on %s with %s\n", proj.SlugID, iss.Identifier)
			return nil
		},
	}
	updateCmd.Flags().StringVar(&decisionKey, "decision", "", "Decision issue key (e.g. SHL-4)")
	updateCmd.Flags().StringVar(&gist, "gist", "", "One-line summary of the locked decision")
	updateCmd.Flags().StringVarP(&serverFlag, "server", "L", "", "Target tmux workspace server or Grid workspace for default bound plan")
	updateCmd.Flags().StringVar(&workspaceFlag, "workspace", "", "Target Grid workspace (slug or ws_id)")
	updateCmd.Flags().StringVar(&accountFlag, "account", "", "Target connected Linear org slug")
	updateCmd.Flags().BoolVar(&asJSON, "json", false, "Emit JSON envelope")

	cmd.AddCommand(updateCmd)
	return cmd
}

func finishPlanResult(sink outputSink, asJSON bool, result any, err error) error {
	if asJSON {
		return sink.Envelope(result, err)
	}
	return err
}
