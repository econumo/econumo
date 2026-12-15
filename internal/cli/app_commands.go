package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	appauthserver "github.com/econumo/econumo/internal/authserver"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	usageAppRegister     = "app:register <name> [<redirect-uri>...] [--app-url <origin>] [--public] [--confidential]"
	usageAppList         = "app:list [--global] [--user]"
	usageAppShow         = "app:show <id>"
	usageAppUpdate       = "app:update <id> [--name <name>] [--redirect-uri <uri>]... [--app-url <origin> | --no-app-url | --refresh]"
	usageAppMakeGlobal   = "app:make-global <id>"
	usageAppRotateSecret = "app:rotate-secret <id>"
	usageAppDisconnect   = "app:disconnect <id> [--user <user-id>]"
	usageAppDelete       = "app:delete <id>"
	usageAppPreinstall   = "app:preinstall <id> [--notifications] [--ai] | app:preinstall <id> --off"
)

// appCommands manage OAuth apps: global ones the operator registers, and the
// user apps MCP clients register for themselves. Secrets are printed once to
// stdout and never logged; audit lines carry ids only.
func appCommands() []command {
	return []command{
		{name: "app:register", summary: "Register a global OAuth app: " + usageAppRegister, run: runAppRegister},
		{name: "app:list", summary: "List OAuth apps: " + usageAppList, run: runAppList},
		{name: "app:show", summary: "Show an OAuth app and its connections: " + usageAppShow, run: runAppShow},
		{name: "app:update", summary: "Rename a global app, replace its redirect URIs or change its app URL: " + usageAppUpdate, run: runAppUpdate},
		{name: "app:make-global", summary: "Turn a user app into a global one: " + usageAppMakeGlobal, run: runAppMakeGlobal},
		{name: "app:rotate-secret", summary: "Replace a confidential app's secret: " + usageAppRotateSecret, run: runAppRotateSecret},
		{name: "app:disconnect", summary: "Revoke an app's connections: " + usageAppDisconnect, run: runAppDisconnect},
		{name: "app:delete", summary: "Revoke an app's connections and delete it: " + usageAppDelete, run: runAppDelete},
		{name: "app:preinstall", summary: "Install a global app for every user, approved by you: " + usageAppPreinstall, run: runAppPreinstall},
	}
}

// parseAppArgs lets flags appear anywhere among the positionals, as "--k v" or
// "--k=v". Bool flags take no value; repeated value flags accumulate. Names
// are given without the leading dashes.
func parseAppArgs(args []string, boolFlags, valueFlags []string) ([]string, map[string][]string, error) {
	var positional []string
	flags := map[string][]string{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			positional = append(positional, a)
			continue
		}
		name, value, hasValue := strings.Cut(strings.TrimPrefix(a, "--"), "=")
		switch {
		case !strings.HasPrefix(a, "--"):
			return nil, nil, fmt.Errorf("unknown option %q", a)
		case slices.Contains(boolFlags, name):
			if hasValue {
				return nil, nil, fmt.Errorf("option --%s takes no value", name)
			}
			flags[name] = append(flags[name], "")
		case slices.Contains(valueFlags, name):
			if !hasValue {
				if i+1 >= len(args) || strings.HasPrefix(args[i+1], "--") {
					return nil, nil, fmt.Errorf("option --%s needs a value", name)
				}
				i++
				value = args[i]
			}
			flags[name] = append(flags[name], value)
		default:
			return nil, nil, fmt.Errorf("unknown option %q", a)
		}
	}
	return positional, flags, nil
}

func parseAppID(raw string) (vo.Id, error) {
	id, err := vo.ParseId(strings.TrimSpace(raw))
	if err != nil {
		return vo.Id{}, fmt.Errorf("invalid app id %q", raw)
	}
	return id, nil
}

func singleAppID(args []string, usage string) (vo.Id, error) {
	pos, _, err := parseAppArgs(args, nil, nil)
	if err != nil {
		return vo.Id{}, err
	}
	if len(pos) != 1 {
		return vo.Id{}, usageErr(usage)
	}
	return parseAppID(pos[0])
}

// With --app-url the app is public unless --confidential, and its origin
// joins the redirect URIs; without it, confidential unless --public.
func runAppRegister(ctx context.Context, c *container, args []string) error {
	pos, flags, err := parseAppArgs(args, []string{"public", "confidential"}, []string{"app-url"})
	if err != nil {
		return err
	}
	appURLs := flags["app-url"]
	public, confidential := len(flags["public"]) > 0, len(flags["confidential"]) > 0
	embeddable := len(appURLs) > 0
	if len(pos) < 1 || len(appURLs) > 1 || (public && confidential) || (!embeddable && (confidential || len(pos) < 2)) {
		return usageErr(usageAppRegister)
	}
	var client model.OAuthClient
	var secret string
	if embeddable {
		public = !confidential
		client, secret, err = c.apps.RegisterEmbeddableApp(ctx, pos[0], appURLs[0], pos[1:], confidential)
	} else {
		client, secret, err = c.apps.RegisterGlobalApp(ctx, pos[0], pos[1:], public)
	}
	if err != nil {
		return err
	}
	slog.Info("app-register", "client_id", client.ID.String(), "public", public, "embeddable", embeddable)
	fmt.Printf("App %q registered (global).\n", client.Name)
	fmt.Printf("client_id: %s\n", client.ID)
	if public {
		fmt.Println("client_secret: none (public client, PKCE only)")
	} else {
		fmt.Printf("client_secret: %s\n", secret)
		fmt.Println("The secret is shown only once.")
	}
	if !c.apps.Enabled() {
		fmt.Fprintln(os.Stderr, "warning: the OAuth server is disabled (ECONUMO_URL is not an https origin (or an http loopback origin)); the app will work once it is enabled")
	}
	if embeddable {
		warnAppsOff(c)
	}
	return nil
}

func warnAppsOff(c *container) {
	if c.cfg.AppsDisabled {
		fmt.Fprintln(os.Stderr, "warning: embedded apps are off (ECONUMO_APPS is not true); the app stays inert until they are turned on")
	}
}

func runAppList(ctx context.Context, c *container, args []string) error {
	pos, flags, err := parseAppArgs(args, []string{"global", "user"}, nil)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return usageErr(usageAppList)
	}
	wantGlobal, wantUser := len(flags["global"]) > 0, len(flags["user"]) > 0
	if !wantGlobal && !wantUser {
		wantGlobal, wantUser = true, true
	}
	apps, err := c.apps.ListApps(ctx)
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tKIND\tNAME\tREDIRECT\tOWNER\tCREATED\tLAST USED\tORIGIN\tPERMISSIONS\tFETCHED\tFOR EVERYONE\tCONNECTIONS")
	for _, a := range apps {
		if (a.Client.IsGlobal && !wantGlobal) || (!a.Client.IsGlobal && !wantUser) {
			continue
		}
		redirect := "-"
		if len(a.Client.RedirectURIs) > 0 {
			if host, _ := appauthserver.RedirectHost(a.Client.RedirectURIs[0]); host != "" {
				redirect = host
			}
		}
		origin, permissions, fetched := appEmbedding(a.Client)
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", a.Client.ID, appKind(a.Client), a.Client.Name, redirect,
			appOwner(a.Client), formatTime(a.Client.CreatedAt), appLastUsed(a), origin, permissions, fetched, appPreinstalled(a.Client), appConnections(a))
	}
	return w.Flush()
}

func runAppShow(ctx context.Context, c *container, args []string) error {
	id, err := singleAppID(args, usageAppShow)
	if err != nil {
		return err
	}
	a, err := c.apps.GetApp(ctx, id)
	if err != nil {
		return err
	}
	auth := "confidential"
	if a.Client.SecretHash == nil {
		auth = "public"
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 1, ' ', 0)
	fmt.Fprintf(w, "ID:\t%s\n", a.Client.ID)
	fmt.Fprintf(w, "Name:\t%s\n", a.Client.Name)
	fmt.Fprintf(w, "Kind:\t%s\n", appKind(a.Client))
	fmt.Fprintf(w, "Owner:\t%s\n", appOwner(a.Client))
	fmt.Fprintf(w, "Auth:\t%s\n", auth)
	fmt.Fprintf(w, "Created:\t%s\n", formatTime(a.Client.CreatedAt))
	fmt.Fprintf(w, "Last used:\t%s\n", appLastUsed(a))
	if err := w.Flush(); err != nil {
		return err
	}
	embeddable := "no"
	if a.Client.App != nil {
		embeddable = "yes"
	}
	origin, permissions, fetched := appEmbedding(a.Client)
	fmt.Printf("Embeddable: %s\n", embeddable)
	fmt.Printf("Origin: %s\n", origin)
	fmt.Printf("Permissions: %s\n", permissions)
	fmt.Printf("Manifest fetched: %s\n", fetched)
	fmt.Printf("Installed for everyone: %s\n", appPreinstalled(a.Client))
	if a.Client.App != nil && a.Client.App.Manifest.Issuers != nil {
		is := a.Client.App.Manifest.Issuers
		note := ""
		if c.apps.ExcludesThisServer(a.Client) {
			note = " (not this server: users cannot open it)"
		}
		fmt.Printf("Issuers: %s%s\n", strings.Join(is, ", "), note)
	}
	fmt.Println("Redirect URIs:")
	for _, u := range a.Client.RedirectURIs {
		fmt.Printf("  %s\n", u)
	}
	fmt.Printf("Connections: %s\n", appConnections(a))
	if len(a.Grants) == 0 {
		return nil
	}
	fmt.Println()
	w = tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "USER\tSCOPE\tCONNECTED\tLAST USED")
	for _, g := range a.Grants {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", g.UserID, g.Scope, formatTime(g.CreatedAt), formatTime(g.LastUsedAt))
	}
	return w.Flush()
}

// runAppUpdate validates every argument before changing anything, and changes
// the app URL first, so that a fetch that fails leaves the name and redirect
// URIs untouched too.
func runAppUpdate(ctx context.Context, c *container, args []string) error {
	pos, flags, err := parseAppArgs(args, []string{"no-app-url", "refresh"}, []string{"name", "redirect-uri", "app-url"})
	if err != nil {
		return err
	}
	names, uris, appURLs := flags["name"], flags["redirect-uri"], flags["app-url"]
	setURL, clearURL, refresh := len(appURLs) > 0, len(flags["no-app-url"]) > 0, len(flags["refresh"]) > 0
	appOps := 0
	for _, on := range []bool{setURL, clearURL, refresh} {
		if on {
			appOps++
		}
	}
	if len(pos) != 1 || len(names) > 1 || len(appURLs) > 1 || appOps > 1 || (len(names) == 0 && len(uris) == 0 && appOps == 0) {
		return usageErr(usageAppUpdate)
	}
	id, err := parseAppID(pos[0])
	if err != nil {
		return err
	}
	var name *string
	if len(names) == 1 {
		name = &names[0]
	}
	if setURL {
		origin, err := model.NormalizeAppOrigin(appURLs[0])
		if err != nil {
			return err
		}
		// The app's origin stays among the redirect URIs the operator lists.
		if len(uris) > 0 && !slices.Contains(uris, origin) {
			uris = append(uris, origin)
		}
	}
	if err := appauthserver.ValidateGlobalAppUpdate(name, uris); err != nil {
		return err
	}
	attrs := []any{"client_id", id.String()}
	revoked, wasEmbeddable := false, true
	switch {
	case setURL:
		revoked, err = c.apps.SetAppURL(ctx, id, appURLs[0])
		attrs = append(attrs, "app_url", "set", "revoked", revoked)
	case clearURL:
		revoked, err = c.apps.ClearAppURL(ctx, id)
		wasEmbeddable = revoked
		attrs = append(attrs, "app_url", "cleared", "revoked", revoked)
	case refresh:
		revoked, err = c.apps.RefreshApp(ctx, id)
		attrs = append(attrs, "refresh", true, "revoked", revoked)
	}
	if err != nil {
		return err
	}
	if len(names) > 0 || len(uris) > 0 {
		if err := c.apps.UpdateGlobalApp(ctx, id, name, uris); err != nil {
			return err
		}
	}
	slog.Info("app-update", attrs...)
	if refresh {
		// The refresh stores what the app now says, as the daily one would.
		if a, err := c.apps.GetApp(ctx, id); err == nil && c.apps.ExcludesThisServer(a.Client) {
			return errors.New("the app's manifest no longer lists this server among its issuers: users still see it but cannot open it")
		}
	}
	if !wasEmbeddable {
		fmt.Printf("App %s has no app URL; nothing to clear.\n", id)
	}
	if wasEmbeddable || len(names) > 0 || len(uris) > 0 {
		fmt.Printf("App %s updated.\n", id)
	}
	if revoked {
		fmt.Println("Its approvals and connections were revoked: users approve the app again.")
	}
	if setURL {
		warnAppsOff(c)
	}
	return nil
}

func runAppMakeGlobal(ctx context.Context, c *container, args []string) error {
	id, err := singleAppID(args, usageAppMakeGlobal)
	if err != nil {
		return err
	}
	if err := c.apps.MakeAppGlobal(ctx, id); err != nil {
		return err
	}
	slog.Info("app-make-global", "client_id", id.String())
	fmt.Printf("App %s is now global.\n", id)
	return nil
}

func runAppRotateSecret(ctx context.Context, c *container, args []string) error {
	id, err := singleAppID(args, usageAppRotateSecret)
	if err != nil {
		return err
	}
	secret, err := c.apps.RotateAppSecret(ctx, id)
	if err != nil {
		return err
	}
	slog.Info("app-rotate-secret", "client_id", id.String())
	fmt.Printf("client_secret: %s\n", secret)
	fmt.Println("The old secret no longer works.")
	return nil
}

func runAppDisconnect(ctx context.Context, c *container, args []string) error {
	pos, flags, err := parseAppArgs(args, nil, []string{"user"})
	if err != nil {
		return err
	}
	if len(pos) != 1 || len(flags["user"]) > 1 {
		return usageErr(usageAppDisconnect)
	}
	id, err := parseAppID(pos[0])
	if err != nil {
		return err
	}
	attrs := []any{"client_id", id.String()}
	var userID *vo.Id
	if len(flags["user"]) == 1 {
		raw := flags["user"][0]
		u, err := vo.ParseId(strings.TrimSpace(raw))
		if err != nil {
			return fmt.Errorf("invalid user id %q", raw)
		}
		userID = &u
		attrs = append(attrs, "user_id", u.String())
	}
	n, err := c.apps.DisconnectApp(ctx, id, userID)
	if err != nil {
		return err
	}
	slog.Info("app-disconnect", append(attrs, "grants", n)...)
	fmt.Printf("%d connection(s) revoked.\n", n)
	return nil
}

// runAppPreinstall approves a global app for every user, so they open it with
// no consent screen; --off stops that for users who have not opened it yet.
func runAppPreinstall(ctx context.Context, c *container, args []string) error {
	pos, flags, err := parseAppArgs(args, []string{"notifications", "ai", "off"}, nil)
	if err != nil {
		return err
	}
	off, notify, ai := len(flags["off"]) > 0, len(flags["notifications"]) > 0, len(flags["ai"]) > 0
	if len(pos) != 1 || off && (notify || ai) {
		return usageErr(usageAppPreinstall)
	}
	id, err := parseAppID(pos[0])
	if err != nil {
		return err
	}
	if off {
		cleared, err := c.apps.StopPreinstall(ctx, id)
		if err != nil {
			return err
		}
		slog.Info("app-preinstall-off", "client_id", id.String(), "cleared", cleared)
		if !cleared {
			fmt.Println("The app was not installed for everyone.")
			return nil
		}
		fmt.Println("The app is no longer installed for everyone. Users who already opened it keep it; app:disconnect revokes their access.")
		return nil
	}
	var grant []model.Permission
	if notify {
		grant = append(grant, model.PermissionNotifications)
	}
	if ai {
		grant = append(grant, model.PermissionAI)
	}
	p, err := c.apps.PreinstallApp(ctx, id, grant)
	if nr := (appauthserver.PreinstallNotRequestedError{}); errors.As(err, &nr) {
		return preinstallNotRequested(nr.Permission)
	}
	if errors.Is(err, appauthserver.ErrAppNotGlobal) {
		return errors.New("only a global app can be installed for everyone")
	}
	if errors.Is(err, appauthserver.ErrAppNotEmbeddable) || errors.Is(err, appauthserver.ErrAppNotFetched) {
		return errors.New("the app has no app URL with a fetched manifest")
	}
	if errors.Is(err, appauthserver.ErrManifestInvalid) {
		return fmt.Errorf("the app's stored manifest is not valid: refresh it with app:update %s --refresh, then run the command again", id)
	}
	if err != nil {
		return err
	}
	slog.Info("app-preinstall", "client_id", id.String(), "permissions", string(p.Requested), "granted", string(p.Granted))
	fmt.Printf("Installed for everyone: %s, permissions %s, granted %s.\n", p.Origin, permissionNames(p.Requested), permissionNames(p.Granted))
	fmt.Println("Users without the app open it with no consent screen. A change of its address or permissions ends this until you run the command again.")
	if p.Requested.Has(model.PermissionNotifications) && !p.Granted.Has(model.PermissionNotifications) {
		fmt.Println("The app asks to send notifications; without --notifications it may not.")
	}
	if p.Requested.Has(model.PermissionAI) && !p.Granted.Has(model.PermissionAI) {
		fmt.Println("The app asks to use AI; without --ai it may not.")
	}
	warnAppsOff(c)
	return nil
}

// preinstallNotRequested names the flag of the permission: each optional
// permission's flag is its name.
func preinstallNotRequested(p model.Permission) error {
	switch p {
	case model.PermissionAI:
		return errors.New("--ai: the app's manifest does not ask to use AI")
	case model.PermissionNotifications:
		return errors.New("--notifications: the app's manifest does not ask to send notifications")
	}
	return fmt.Errorf("--%s: the app's manifest does not ask for this permission", p)
}

func preinstallState(p *model.AppPreinstall, perm model.Permission) string {
	switch {
	case p.Granted.Has(perm):
		return "allowed"
	case p.Requested.Has(perm):
		return "withheld"
	}
	return "not asked"
}

// permissionNames is a set in display order, space-joined.
func permissionNames(s model.PermissionSet) string { return strings.Join(s.Names(), " ") }

// appPreinstalled is "no", or "yes" with what happens to the optional permissions.
func appPreinstalled(c model.OAuthClient) string {
	if c.App == nil || c.App.Preinstall == nil {
		return "no"
	}
	p := c.App.Preinstall
	return "yes (notifications " + preinstallState(p, model.PermissionNotifications) + ", AI " + preinstallState(p, model.PermissionAI) + ")"
}

func runAppDelete(ctx context.Context, c *container, args []string) error {
	id, err := singleAppID(args, usageAppDelete)
	if err != nil {
		return err
	}
	n, err := c.apps.DeleteApp(ctx, id)
	if err != nil {
		return err
	}
	slog.Info("app-delete", "client_id", id.String(), "grants", n)
	fmt.Printf("App %s deleted (%d connection(s) revoked).\n", id, n)
	return nil
}

// appEmbedding returns the origin, the permissions the manifest asks and the
// manifest fetch time, "-" each for an app that is not embeddable.
func appEmbedding(c model.OAuthClient) (origin, permissions, fetched string) {
	if c.App == nil {
		return "-", "-", "-"
	}
	return c.App.Origin, permissionNames(c.App.Manifest.Asks(c.App.Origin).Requested), formatTime(c.App.FetchedAt)
}

func appKind(c model.OAuthClient) string {
	if c.IsGlobal {
		return "global"
	}
	return "user"
}

func appOwner(c model.OAuthClient) string {
	if c.OwnerUserID == nil {
		return "-"
	}
	return c.OwnerUserID.String()
}

func formatTime(t time.Time) string { return t.UTC().Format(datetime.Layout) }

func appLastUsed(a model.OAuthApp) string {
	var last *time.Time
	if a.Client.LastUsedAt != nil {
		last = a.Client.LastUsedAt
	}
	for i := range a.Grants {
		if last == nil || a.Grants[i].LastUsedAt.After(*last) {
			last = &a.Grants[i].LastUsedAt
		}
	}
	if last == nil {
		return "never"
	}
	return formatTime(*last)
}

// appConnections counts live grants; for a user app it also counts those of
// users other than its owner, which only predate ownership and mark a client
// several people share (a candidate for app:make-global).
func appConnections(a model.OAuthApp) string {
	n := len(a.Grants)
	if a.Client.IsGlobal || a.Client.OwnerUserID == nil {
		return fmt.Sprint(n)
	}
	others := 0
	for _, g := range a.Grants {
		if !g.UserID.Equal(*a.Client.OwnerUserID) {
			others++
		}
	}
	if others == 0 {
		return fmt.Sprint(n)
	}
	return fmt.Sprintf("%d (%d from other users)", n, others)
}
