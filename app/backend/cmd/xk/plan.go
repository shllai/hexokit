package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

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
	planEndpoint               = linear.DefaultEndpoint
	planOAuthAuthorizeURL      = linear.DefaultOAuthAuthorizeURL
	planOAuthTokenURL          = linear.DefaultOAuthTokenURL
	planOpenBrowserFn             = openBrowserURL
	planOAuthClientIDSettingFn    = func() string { return settings.Load().LinearOAuthClientID }
	planOAuthRedirectURISettingFn = func() string { return settings.Load().LinearOAuthRedirectURI }
	planOriginalTMUXFn            = func() string { return tmux.OriginalTMUX }
	planGetBindingFn           = tmux.GetPlanProject
	planSetBindingFn           = tmux.SetPlanProject
	planClearBindingFn         = tmux.ClearPlanProject
	planListServersFn          = tmux.ListServers
	planLocalIdentityFn        = resolveLocalHostIdentity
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
	// If planOAuthPathFn was overridden (such as in unit tests), keep
	// linear-accounts.json in the same directory so tests never touch the real
	// $XDG_STATE_HOME. In production, oauthPath's dir IS the resolved apphome
	// state directory.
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
	accounts, err := store.ResolveAccounts()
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
	if v := strings.TrimSpace(planOAuthClientIDSettingFn()); v != "" {
		return v
	}
	return linear.DefaultOAuthClientID
}

func resolveLinearOAuthRedirectURI(flagVal string, port int) (redirectURI string, useLoopback bool, err error) {
	raw := strings.TrimSpace(flagVal)
	if raw == "" && port > 0 {
		return "", true, nil
	}
	if raw == "" {
		raw = strings.TrimSpace(os.Getenv(linear.EnvOAuthRedirectURI))
	}
	if raw == "" {
		raw = strings.TrimSpace(planOAuthRedirectURISettingFn())
	}
	if raw == "" {
		return linear.DefaultOAuthRedirectURI, false, nil
	}
	u, verr := linear.ValidateOAuthRedirectURI(raw)
	if verr != nil {
		return "", false, verr
	}
	return u.String(), u.Scheme == "http", nil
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

func resolvePlanProjectRef(ctx context.Context, argRef, serverFlag string) (string, string, error) {
	server := planServer(serverFlag)
	if parsed := linear.ParseProjectRef(argRef); parsed.SlugID != "" {
		return linear.FormatBindingRef(parsed.OrgSlug, parsed.SlugID), server, nil
	}
	bound, err := planGetBindingFn(ctx, server)
	if err != nil {
		return "", server, err
	}
	if bound == "" {
		return "", server, fmt.Errorf("no project specified and workspace %q has no bound plan (pass <project-id> or run `xk plan bind <project-id>`)", server)
	}
	return bound, server, nil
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
	cmd.AddCommand(newPlanLinkCmd())
	cmd.AddCommand(newPlanUnlinkCmd())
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
		Short: "Authenticate with Linear via OAuth 2.0 PKCE copy-paste flow",
		Long: `Authenticate HexoKit with Linear using OAuth 2.0 Authorization Code + PKCE
(S256) and save the resulting Bearer tokens with mode 0600 in
linear-accounts.json (preserving other connected orgs).

By default, login uses HexoKit's built-in public PKCE Linear app and the static
https://shll.ai/oauth/linear/callback/ copy-paste page (works locally and over
SSH with zero port-forwarding). Pass --port or a loopback --redirect-uri to use
a local loopback callback listener for an org-private Linear app.

Precedence:
  Client ID:    --client-id > LINEAR_OAUTH_CLIENT_ID > linear.oauth_client_id > built-in default
  Redirect URI: --redirect-uri > --port (loopback) > LINEAR_OAUTH_REDIRECT_URI > linear.oauth_redirect_uri > https://shll.ai/oauth/linear/callback/`,
		Args: usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			sink := newSink(cmd)
			clientID := resolveLinearOAuthClientID(loginClientID)
			if strings.ContainsAny(clientID, " \t\r\n") {
				return finishPlanResult(sink, loginJSON, nil, usageError(errors.New(
					"linear OAuth client_id must not contain whitespace",
				)))
			}
			redirectURI, useLoopback, err := resolveLinearOAuthRedirectURI(loginRedirectURI, loginPort)
			if err != nil {
				return finishPlanResult(sink, loginJSON, nil, usageError(err))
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

			canOpenBrowser := !loginNoBrowser && os.Getenv("SSH_CONNECTION") == "" && os.Getenv("SSH_TTY") == ""
			oauthCfg := linear.OAuthLoginConfig{
				ClientID:     clientID,
				AuthorizeURL: planOAuthAuthorizeURL,
				TokenURL:     planOAuthTokenURL,
				Port:         loginPort,
				RedirectURI:  redirectURI,
				OnAuthURL: func(authURL string) error {
					if !loginJSON {
						sink.Notef("Open this URL to authenticate with Linear:\n  %s\n", authURL)
						if !useLoopback {
							sink.Notef("After approving, click \"Copy callback URL\" and paste it below:\n")
						}
					}
					if canOpenBrowser {
						if openErr := planOpenBrowserFn(loginCtx, authURL); openErr != nil && !loginJSON {
							sink.Notef("warning: could not launch browser automatically (%v); open the URL above manually\n", openErr)
						}
					}
					return nil
				},
			}
			var creds linear.OAuthCredentials
			if useLoopback {
				creds, err = linear.RunOAuthPKCELogin(loginCtx, oauthCfg)
			} else {
				creds, err = linear.RunOAuthPKCEManualLogin(loginCtx, oauthCfg, cmd.InOrStdin())
			}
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

			accounts, _ := store.ListAccounts()
			st := linear.CheckAuthAll(keyPath, oauthPath)
			res := planAuthStatusResult{
				AuthStatus: st,
				Accounts:   accounts,
				Account:    savedAccount,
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
	loginCmd.Flags().StringVar(&loginClientID, "client-id", "", "Custom Linear OAuth 2.0 application client_id (overrides LINEAR_OAUTH_CLIENT_ID, linear.oauth_client_id, and built-in default)")
	loginCmd.Flags().IntVar(&loginPort, "port", 0, "Opt-in loopback callback port for org-private loopback apps (default: use copy-paste redirect URI)")
	loginCmd.Flags().StringVar(&loginRedirectURI, "redirect-uri", "", "Custom OAuth redirect URI (https:// copy-paste or loopback http://; overrides LINEAR_OAUTH_REDIRECT_URI, linear.oauth_redirect_uri, and https://shll.ai/oauth/linear/callback/)")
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

			accounts, _ := store.ListAccounts()
			st := linear.CheckAuthAll(keyPath, oauthPath)
			res := planAuthStatusResult{
				AuthStatus: st,
				Accounts:   accounts,
				Account:    savedAccount,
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
			accounts, _ := store.ListAccounts()
			st := linear.CheckAuthAll(keyPath, oauthPath)
			res := planAuthStatusResult{
				AuthStatus: st,
				Accounts:   accounts,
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
	Accounts []linear.AccountMetadata `json:"accounts,omitempty"`
	Account  *linear.AccountMetadata  `json:"account,omitempty"`
	Verified []planAuthAccountStatus  `json:"verified_accounts,omitempty"`
	Viewer   *linear.Viewer           `json:"viewer,omitempty"`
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

	accounts, err := store.ListAccounts()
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
		AuthStatus: linear.CheckAuthAll(keyPath, oauthPath),
		Accounts:   accounts,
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
		refreshed, rerr := store.ListAccounts()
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
		sink.Dataf("linear auth: not configured (run `xk plan auth login` or `xk plan auth set -`)\n")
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
			res, err := client.EnsurePlanSchema(cmd.Context(), target.ID)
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
	OwnerHost       string   `json:"owner_host,omitempty"`
	Linked          bool     `json:"linked"`
	BoundWorkspaces []string `json:"bound_workspaces,omitempty"`
}

func newPlanListCmd() *cobra.Command {
	var accountFlag string
	var allFlag bool
	var mineFlag bool
	var leadFlag string
	var hostFlag string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List linked HexoKit plans (bound or carrying the `plan` label) across connected orgs",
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
			projects, err := fetchPlanListProjects(cmd.Context(), router, acct, allFlag, asJSON, sink)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}

			bindings, rawRefs := collectWorkspaceBindingsWithRefs(cmd.Context())
			labeled := make(map[string]bool, len(projects)*2)
			seen := make(map[string]bool, len(projects)*2)
			for _, p := range projects {
				for _, id := range []string{p.SlugID, p.ID} {
					if id == "" {
						continue
					}
					seen[id] = true
					if !allFlag || p.HasLabel(linear.PlanProjectLabel) {
						labeled[id] = true
					}
				}
			}

			ownerHosts := map[string]string{}
			if !allFlag && len(rawRefs) > 0 {
				projects = mergeUnlabeledBoundProjects(cmd.Context(), router, acct, projects, rawRefs, seen, ownerHosts, asJSON, sink)
			}

			rows := buildPlanListRows(projects, labeled, bindings, ownerHosts)
			rows = filterAndEnrichPlanListRows(cmd.Context(), router, acct, rows, mineFlag, leadFlag, hostFlag)

			hasOrgCol := false
			hasLeadCol := false
			for _, r := range rows {
				if r.OrgSlug != "" {
					hasOrgCol = true
				}
				if r.Lead != nil {
					hasLeadCol = true
				}
			}
			if asJSON {
				return sink.Envelope(rows, nil)
			}
			renderPlanListTable(sink, rows, hasOrgCol, hasLeadCol, allFlag)
			return nil
		},
	}
	cmd.Flags().StringVar(&accountFlag, "account", "", "Filter to a connected Linear org slug")
	cmd.Flags().BoolVar(&allFlag, "all", false, "List all accessible Linear projects regardless of `plan` label")
	cmd.Flags().BoolVar(&mineFlag, "mine", false, "Filter to plans whose Linear Project lead is the authenticated user")
	cmd.Flags().StringVar(&leadFlag, "lead", "", "Filter by Linear Project lead (substring on name/display_name/email, or unassigned/none)")
	cmd.Flags().StringVar(&hostFlag, "host", "", "Filter by execution owner_host or local binding (self, unassigned/none, or host name)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Emit JSON envelope")
	return cmd
}

func buildPlanListRows(
	projects []linear.ProjectSummary,
	labeled map[string]bool,
	bindings map[string][]string,
	ownerHosts map[string]string,
) []planListRow {
	rows := make([]planListRow, 0, len(projects))
	for _, p := range projects {
		ws := bindings[p.SlugID]
		if len(ws) == 0 && p.ID != "" {
			ws = bindings[p.ID]
		}
		rows = append(rows, planListRow{
			ProjectSummary:  p,
			OwnerHost:       ownerHosts[p.SlugID],
			Linked:          p.HasLabel(linear.PlanProjectLabel) || labeled[p.SlugID] || (p.ID != "" && labeled[p.ID]),
			BoundWorkspaces: ws,
		})
	}
	return rows
}

func filterAndEnrichPlanListRows(
	ctx context.Context,
	router *linear.MultiHostCache,
	acct string,
	rows []planListRow,
	mine bool,
	leadQuery string,
	hostQuery string,
) []planListRow {
	// Pre-filter by --mine and --lead before resolving owner_host remotely so
	// offline --host runs only fetch GetProject for matching candidates.
	leadTrim := strings.TrimSpace(leadQuery)
	if mine || leadTrim != "" {
		viewers := map[string]*linear.Viewer{}
		filtered := make([]planListRow, 0, len(rows))
		for _, r := range rows {
			if mine {
				v := resolvePlanListViewer(ctx, router, acct, r.ProjectSummary, viewers)
				if !planLeadMatchesViewer(r.Lead, v) {
					continue
				}
			}
			if leadTrim != "" && !planLeadMatchesQuery(r.Lead, leadTrim) {
				continue
			}
			filtered = append(filtered, r)
		}
		rows = filtered
	}

	hostTrim := strings.TrimSpace(hostQuery)
	daemonOwners, daemonOK := fetchDaemonPlanOwnerHosts(ctx, acct)
	for i := range rows {
		if rows[i].OwnerHost == "" {
			rows[i].OwnerHost = daemonOwners[rows[i].SlugID]
		}
	}
	if hostTrim != "" {
		// When --host is active and daemon didn't cover every candidate, fetch
		// Project.Policy.OwnerHost directly for uncovered candidates.
		for i := range rows {
			if rows[i].OwnerHost != "" {
				continue
			}
			if daemonOK {
				if _, covered := daemonOwners[rows[i].SlugID]; covered {
					continue
				}
			}
			ref := linear.FormatBindingRef(cmp.Or(acct, rows[i].OrgSlug), rows[i].SlugID)
			if _, projRef, client, err := router.ResolveProjectClient(ctx, acct, ref); err == nil {
				if proj, perr := client.GetProject(ctx, projRef.SlugID); perr == nil {
					rows[i].OwnerHost = strings.TrimSpace(proj.Policy.OwnerHost)
				}
			}
		}
		selfID := planLocalIdentityFn(ctx)
		filtered := make([]planListRow, 0, len(rows))
		for _, r := range rows {
			if planRowMatchesHost(r, hostTrim, selfID) {
				filtered = append(filtered, r)
			}
		}
		rows = filtered
	}
	return rows
}

func resolvePlanListViewer(
	ctx context.Context,
	router *linear.MultiHostCache,
	acct string,
	p linear.ProjectSummary,
	cache map[string]*linear.Viewer,
) *linear.Viewer {
	key := strings.ToLower(strings.TrimSpace(acct))
	if key == "" && p.SlugID != "" {
		key = router.AccountKeyForSlug(p.SlugID)
	}
	if key == "" {
		key = strings.ToLower(strings.TrimSpace(p.OrgSlug))
	}
	if key == "" {
		if store, err := planAccountStore(); err == nil {
			if accs, _, aerr := store.ResolveAccounts(); aerr == nil && len(accs) == 1 {
				key = accs[0].Metadata.OrgSlug
			}
		}
	}
	if key == "" {
		return nil
	}
	if v, ok := cache[key]; ok {
		return v
	}
	v, err := router.ResolveViewer(ctx, key)
	if err != nil && errors.Is(err, linear.ErrAccountNotFound) {
		if store, serr := planAccountStore(); serr == nil {
			if accs, _, aerr := store.ResolveAccounts(); aerr == nil && len(accs) == 1 {
				key = accs[0].Metadata.OrgSlug
				if cached, ok := cache[key]; ok {
					return cached
				}
				v, err = router.ResolveViewer(ctx, key)
			}
		}
	}
	if err != nil || (v.ID == "" && v.Email == "") {
		cache[key] = nil
		return nil
	}
	cache[key] = &v
	return &v
}

func planLeadMatchesViewer(lead *linear.ProjectLead, viewer *linear.Viewer) bool {
	if lead == nil || viewer == nil {
		return false
	}
	if lead.ID != "" && viewer.ID != "" {
		return lead.ID == viewer.ID
	}
	if viewer.ID == "" && lead.Email != "" && viewer.Email != "" {
		return strings.EqualFold(lead.Email, viewer.Email)
	}
	return false
}

func planLeadMatchesQuery(lead *linear.ProjectLead, query string) bool {
	want := strings.ToLower(strings.TrimSpace(query))
	if want == "unassigned" || want == "none" {
		return lead == nil || (lead.ID == "" && lead.Name == "" && lead.DisplayName == "" && lead.Email == "")
	}
	if lead == nil {
		return false
	}
	return strings.Contains(strings.ToLower(lead.Name), want) ||
		strings.Contains(strings.ToLower(lead.DisplayName), want) ||
		strings.Contains(strings.ToLower(lead.Email), want)
}

func planRowMatchesHost(r planListRow, hostQuery string, selfID localHostIdentity) bool {
	want := strings.ToLower(strings.TrimSpace(hostQuery))
	owner := strings.TrimSpace(r.OwnerHost)
	if want == "unassigned" || want == "none" {
		return owner == "" && len(r.BoundWorkspaces) == 0
	}
	if want == "self" {
		return (owner != "" && selfID.matchesOwnerHost(owner)) || len(r.BoundWorkspaces) > 0
	}
	if owner != "" && strings.EqualFold(owner, want) {
		return true
	}
	if owner == "" && len(r.BoundWorkspaces) > 0 && selfID.matchesOwnerHost(want) {
		return true
	}
	return false
}

func fetchDaemonPlanOwnerHosts(ctx context.Context, acct string) (map[string]string, bool) {
	pctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	origin := planDaemonOriginFn(pctx)
	if origin == "" {
		return nil, false
	}
	reqURL := origin + planDaemonPath("/api/plans?include_unbound=1", acct)
	if strings.Contains(reqURL, "?include_unbound=1?account=") {
		reqURL = origin + "/api/plans?include_unbound=1&account=" + url.QueryEscape(acct)
	}
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false
	}
	var payload struct {
		Plans []struct {
			SlugID    string `json:"slug_id"`
			OwnerHost string `json:"owner_host"`
		} `json:"plans"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return nil, false
	}
	out := make(map[string]string, len(payload.Plans))
	for _, p := range payload.Plans {
		if p.SlugID != "" {
			out[p.SlugID] = strings.TrimSpace(p.OwnerHost)
		}
	}
	return out, true
}

func fetchPlanListProjects(
	ctx context.Context,
	router *linear.MultiHostCache,
	acct string,
	allFlag, asJSON bool,
	sink outputSink,
) ([]linear.ProjectSummary, error) {
	if acct != "" {
		c, err := router.ClientForAccount(acct)
		if err != nil {
			return nil, err
		}
		var projects []linear.ProjectSummary
		if allFlag {
			projects, err = c.ListProjects(ctx)
		} else {
			projects, err = c.ListProjectsByLabel(ctx, linear.PlanProjectLabel)
		}
		if err != nil {
			return nil, err
		}
		if store, serr := planAccountStore(); serr == nil {
			if acc, rerr := store.ResolveAccount(acct); rerr == nil && acc.Metadata.Source == linear.AccountSourceAccounts {
				for i := range projects {
					projects[i].OrgSlug = acc.Metadata.OrgSlug
					projects[i].OrgName = acc.Metadata.OrgName
				}
			}
		}
		return projects, nil
	}

	var (
		res linear.ListProjectsAllResult
		err error
	)
	if allFlag {
		res, err = router.ListProjectsAll(ctx)
	} else {
		res, err = router.ListProjectsByLabelAll(ctx, linear.PlanProjectLabel)
	}
	for aKey, aErr := range res.Errors {
		if !asJSON {
			sink.Notef("warning: account %s failed: %v\n", aKey, aErr)
		}
	}
	if err != nil {
		return nil, err
	}
	return res.Projects, nil
}

// mergeUnlabeledBoundProjects resolves locally bound projects absent from the
// label-filtered set so bound plans remain listed in default `xk plan list`.
func mergeUnlabeledBoundProjects(
	ctx context.Context,
	router *linear.MultiHostCache,
	acct string,
	projects []linear.ProjectSummary,
	rawRefs map[string]string,
	seen map[string]bool,
	ownerHosts map[string]string,
	asJSON bool,
	sink outputSink,
) []linear.ProjectSummary {
	var boundSlugs []string
	for slug := range rawRefs {
		if !seen[slug] {
			boundSlugs = append(boundSlugs, slug)
		}
	}
	if len(boundSlugs) == 0 {
		return projects
	}
	sort.Strings(boundSlugs)
	store, _ := planAccountStore()
	added := false
	for _, slug := range boundSlugs {
		rawRef := rawRefs[slug]
		parsed := linear.ParseProjectRef(rawRef)
		if acct != "" && parsed.OrgSlug != "" && parsed.OrgSlug != acct {
			continue
		}
		accountKey, ref, client, err := router.ResolveProjectClient(ctx, acct, rawRef)
		if err != nil {
			if !asJSON {
				sink.Notef("warning: bound plan %s unavailable: %v\n", rawRef, err)
			}
			continue
		}
		proj, err := client.GetProject(ctx, ref.SlugID)
		if err != nil {
			if !asJSON {
				sink.Notef("warning: bound plan %s unavailable: %v\n", rawRef, err)
			}
			continue
		}
		if oh := strings.TrimSpace(proj.Policy.OwnerHost); oh != "" && proj.SlugID != "" {
			ownerHosts[proj.SlugID] = oh
		}
		if seen[proj.SlugID] || (proj.ID != "" && seen[proj.ID]) {
			continue
		}
		orgSlug, orgName := resolvePlanListOrg(accountKey, proj.URL, store)
		projects = append(projects, linear.ProjectSummary{
			ID:        proj.ID,
			Name:      proj.Name,
			SlugID:    proj.SlugID,
			State:     proj.State,
			URL:       proj.URL,
			OrgSlug:   orgSlug,
			OrgName:   orgName,
			Lead:      proj.Lead,
			UpdatedAt: proj.UpdatedAt,
		})
		if proj.SlugID != "" {
			seen[proj.SlugID] = true
		}
		if proj.ID != "" {
			seen[proj.ID] = true
		}
		added = true
	}
	if added {
		sort.Slice(projects, func(i, j int) bool {
			return projects[i].UpdatedAt.After(projects[j].UpdatedAt)
		})
	}
	return projects
}

func resolvePlanListOrg(accountKey, projectURL string, store *linear.AccountStore) (orgSlug, orgName string) {
	if accountKey != linear.LegacyOAuthAccountSlug && accountKey != linear.LegacyKeyAccountSlug {
		if store != nil {
			if acc, err := store.ResolveAccount(accountKey); err == nil {
				return accountKey, acc.Metadata.OrgName
			}
		}
		return accountKey, ""
	}
	return linear.ParseProjectRef(projectURL).OrgSlug, ""
}

func planLeadLabel(lead *linear.ProjectLead) string {
	if lead == nil {
		return "-"
	}
	return cmp.Or(strings.TrimSpace(lead.Name), strings.TrimSpace(lead.DisplayName), strings.TrimSpace(lead.Email), "-")
}

func renderPlanListTable(sink outputSink, rows []planListRow, hasOrgCol, hasLeadCol, allFlag bool) {
	if len(rows) == 0 {
		if allFlag {
			sink.Dataf("no Linear projects found\n")
		} else {
			sink.Dataf("no linked Linear plans found (pass --all to list all projects)\n")
		}
		return
	}
	tw := tabwriter.NewWriter(sink.data, 0, 2, 2, ' ', 0)
	var header []string
	if hasOrgCol {
		header = append(header, "ORG")
	}
	header = append(header, "SLUG", "STATE")
	if allFlag {
		header = append(header, "LINKED")
	}
	if hasLeadCol {
		header = append(header, "LEAD")
	}
	header = append(header, "WORKSPACE", "NAME")
	fmt.Fprintln(tw, strings.Join(header, "\t"))

	for _, r := range rows {
		ws := "-"
		if len(r.BoundWorkspaces) > 0 {
			ws = strings.Join(r.BoundWorkspaces, ",")
		}
		linkedStr := "-"
		if r.Linked {
			linkedStr = "yes"
		}
		var cols []string
		if hasOrgCol {
			cols = append(cols, cmp.Or(r.OrgSlug, "-"))
		}
		cols = append(cols, r.SlugID, r.State)
		if allFlag {
			cols = append(cols, linkedStr)
		}
		if hasLeadCol {
			cols = append(cols, planLeadLabel(r.Lead))
		}
		cols = append(cols, ws, r.Name)
		fmt.Fprintln(tw, strings.Join(cols, "\t"))
	}
	_ = tw.Flush()
}

func collectWorkspaceBindings(ctx context.Context) map[string][]string {
	bindings, _ := collectWorkspaceBindingsWithRefs(ctx)
	return bindings
}

func collectWorkspaceBindingsWithRefs(ctx context.Context) (map[string][]string, map[string]string) {
	out := make(map[string][]string)
	rawRefs := make(map[string]string)
	servers, err := planListServersFn(ctx)
	if err != nil {
		return out, rawRefs
	}
	for _, s := range servers {
		if raw, err := planGetBindingFn(ctx, s); err == nil && raw != "" {
			if slug := linear.ExtractProjectSlug(raw); slug != "" {
				out[slug] = append(out[slug], s)
				if _, exists := rawRefs[slug]; !exists {
					rawRefs[slug] = raw
				}
			}
		}
	}
	return out, rawRefs
}

// --- xk plan link / unlink ---

type planLinkCLIReceipt struct {
	SlugID  string `json:"slug_id"`
	Name    string `json:"name"`
	OrgSlug string `json:"org_slug,omitempty"`
	OrgName string `json:"org_name,omitempty"`
	Label   string `json:"label"`
	Linked  bool   `json:"linked"`
	Changed bool   `json:"changed"`
	Direct  bool   `json:"direct,omitempty"`
}

func linkOrUnlinkPlanDaemonFirst(ctx context.Context, accountFlag, rawRef string, link bool) (planLinkCLIReceipt, error) {
	parsed := linear.ParseProjectRef(rawRef)
	if parsed.SlugID == "" {
		return planLinkCLIReceipt{}, usageError(errors.New("project id or URL must not be empty"))
	}
	acct, err := validateAccountFlag(accountFlag)
	if err != nil {
		return planLinkCLIReceipt{}, err
	}
	if acct == "" && parsed.OrgSlug != "" {
		acct = parsed.OrgSlug
	}
	verb := "link"
	if !link {
		verb = "unlink"
	}
	var receipt planLinkCLIReceipt
	err = postPlanDaemon(ctx, planDaemonPath("/api/plans/"+url.PathEscape(parsed.SlugID)+"/"+verb, acct), map[string]any{}, &receipt)
	if !errors.Is(err, errNoPlanDaemon) {
		return receipt, err
	}

	accountKey, ref, client, err := planClientForProject(ctx, acct, rawRef)
	if err != nil {
		return planLinkCLIReceipt{}, err
	}
	var (
		proj    linear.Project
		changed bool
	)
	if link {
		proj, changed, err = client.AddProjectLabel(ctx, ref.SlugID, linear.PlanProjectLabel, linear.PlanProjectLabelColor)
	} else {
		proj, changed, err = client.RemoveProjectLabel(ctx, ref.SlugID, linear.PlanProjectLabel)
	}
	if err != nil {
		return planLinkCLIReceipt{}, err
	}
	var orgSlug, orgName string
	if accountKey != linear.LegacyOAuthAccountSlug && accountKey != linear.LegacyKeyAccountSlug {
		orgSlug = accountKey
		if store, serr := planAccountStore(); serr == nil {
			if acc, aerr := store.ResolveAccount(accountKey); aerr == nil {
				orgName = acc.Metadata.OrgName
			}
		}
	}
	return planLinkCLIReceipt{
		SlugID:  cmp.Or(proj.SlugID, ref.SlugID),
		Name:    proj.Name,
		OrgSlug: orgSlug,
		OrgName: orgName,
		Label:   linear.PlanProjectLabel,
		Linked:  link,
		Changed: changed,
		Direct:  true,
	}, nil
}

func newPlanLinkCmd() *cobra.Command {
	return newPlanLinkMutationCmd(true)
}

func newPlanUnlinkCmd() *cobra.Command {
	return newPlanLinkMutationCmd(false)
}

func newPlanLinkMutationCmd(link bool) *cobra.Command {
	var accountFlag string
	var asJSON bool
	use := "link <project-id-or-url>"
	short := "Attach the `plan` project label to a Linear project so it appears in HexoKit"
	if !link {
		use = "unlink <project-id-or-url>"
		short = "Remove the `plan` project label from a Linear project"
	}
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		Args:  usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			sink := newSink(cmd)
			receipt, err := linkOrUnlinkPlanDaemonFirst(cmd.Context(), accountFlag, args[0], link)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			if asJSON {
				return sink.Envelope(receipt, nil)
			}
			label := cmp.Or(receipt.Name, receipt.SlugID)
			switch {
			case link && receipt.Changed:
				sink.Dataf("linked %s (%s) with label %q\n", receipt.SlugID, label, receipt.Label)
			case link:
				sink.Dataf("%s (%s) already carries label %q\n", receipt.SlugID, label, receipt.Label)
			case receipt.Changed:
				sink.Dataf("unlinked %s (%s) (removed label %q)\n", receipt.SlugID, label, receipt.Label)
			default:
				sink.Dataf("%s (%s) did not carry label %q\n", receipt.SlugID, label, receipt.Label)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&accountFlag, "account", "", "Target connected Linear org slug")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Emit JSON envelope")
	return cmd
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
	var accountFlag string
	var takeover bool
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "bind <project-id-or-url>",
		Short: "Bind a HexoKit workspace (@rk_srv_plan_project) to a Linear Project",
		Args:  usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			sink := newSink(cmd)
			parsed := linear.ParseProjectRef(args[0])
			slug := parsed.SlugID
			if slug == "" {
				return finishPlanResult(sink, asJSON, nil, usageError(errors.New("project id or URL must not be empty")))
			}
			server := planServer(serverFlag)
			// Verify the project exists, enforce single-owner fencing, and
			// stamp owner_host when Linear auth is configured.
			projectName := ""
			ownerHost := ""
			previousOwner := ""
			transferred := false
			bindTarget := linear.FormatBindingRef(parsed.OrgSlug, slug)
			var orgSlug string

			linearAuthed := false
			router, rErr := planAccountRouter()
			if rErr == nil {
				acct, err := validateAccountFlag(accountFlag)
				if err != nil {
					return finishPlanResult(sink, asJSON, nil, err)
				}
				accountKey, ref, client, err := router.ResolveProjectClient(cmd.Context(), acct, args[0])
				if err == nil {
					linearAuthed = true
					p, perr := client.GetProject(cmd.Context(), ref.SlugID)
					if perr != nil {
						return finishPlanResult(sink, asJSON, nil, perr)
					}
					if p.SlugID != "" {
						slug = p.SlugID
					}
					projectName = p.Name
					bindTarget = router.BindingTargetForAccount(accountKey, slug)
					if accountKey != linear.LegacyOAuthAccountSlug && accountKey != linear.LegacyKeyAccountSlug {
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
			if err := planSetBindingFn(cmd.Context(), server, bindTarget); err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			if linearAuthed {
				if _, lerr := linkOrUnlinkPlanDaemonFirst(cmd.Context(), cmp.Or(orgSlug, accountFlag), slug, true); lerr != nil {
					sink.Notef("note: could not apply %q label: %v\n", linear.PlanProjectLabel, lerr)
				}
			}
			receipt := map[string]any{
				"workspace":    server,
				"project_slug": slug,
				"project_name": projectName,
				"option":       tmux.PlanProjectOption,
			}
			if orgSlug != "" {
				receipt["org_slug"] = orgSlug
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
	cmd.Flags().StringVarP(&serverFlag, "server", "L", "", "Target tmux workspace server (default: current workspace)")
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
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "unbind",
		Short: "Clear @rk_srv_plan_project on the target workspace",
		Args:  usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			sink := newSink(cmd)
			server := planServer(serverFlag)
			prevSlug, _ := planGetBindingFn(cmd.Context(), server)
			if err := planClearBindingFn(cmd.Context(), server); err != nil {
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
	cmd.Flags().StringVarP(&serverFlag, "server", "L", "", "Target tmux workspace server (default: current workspace)")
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
			slug, server, err := resolvePlanProjectRef(cmd.Context(), argRef, serverFlag)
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
	cmd.Flags().StringVarP(&serverFlag, "server", "L", "", "Target tmux workspace server for default bound plan")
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
			slug, _, err := resolvePlanProjectRef(cmd.Context(), argRef, serverFlag)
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
	cmd.Flags().StringVarP(&serverFlag, "server", "L", "", "Target tmux workspace server for default bound plan")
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
			if srv := planServer(""); srv != "" {
				if slug, bErr := planGetBindingFn(cmd.Context(), srv); bErr == nil && slug != "" {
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
	var title, kind, repo, state, parentKey, desc, serverFlag, accountFlag string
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
			slug, _, err := resolvePlanProjectRef(cmd.Context(), argRef, serverFlag)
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
	cmd.Flags().StringVarP(&serverFlag, "server", "L", "", "Target tmux workspace server for default bound plan")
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
	var decisionKey, gist, serverFlag, accountFlag string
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
			slug, _, err := resolvePlanProjectRef(cmd.Context(), argRef, serverFlag)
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
	updateCmd.Flags().StringVarP(&serverFlag, "server", "L", "", "Target tmux workspace server for default bound plan")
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
