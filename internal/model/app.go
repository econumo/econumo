package model

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/econumo/econumo/internal/shared/netaddr"
	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	AppManifestVersion  = 1
	AppNameMax          = 60
	AppDescriptionMax   = 200
	AppManifestMaxBytes = 64 << 10
	AppLogoMaxBytes     = 64 << 10
	AppPathMax          = 200
	AppLauncherTextMax  = 40
	AppOrderMax         = 50
	// A user at the AppOrderMax install cap also sees every official app.
	AppOrderRequestMax = 200

	AppLogoSVG = "image/svg+xml"
	AppLogoPNG = "image/png"

	AppInstallApproved    = "approved"
	AppInstallUninstalled = "uninstalled"
	// AppInstallConsentRequired is on the launcher but needs the user's own
	// approval: an operator approval never applies to it.
	AppInstallConsentRequired = "consent_required"

	AppManifestPath = "/.well-known/econumo.json"

	AppResetPath     = "/.well-known/econumo-reset.html"
	AppResetMaxBytes = 64 << 10
	// AppResetMarker tells the reset page from a single-page app that answers
	// every address with its own page.
	AppResetMarker = "<title>Econumo app reset</title>"
)

// AppManifestLanguages mirrors i18n.Supported (model may not import infra);
// i18ntest keeps the two sets equal.
var AppManifestLanguages = []string{"en", "ru", "de", "fr", "it", "pt", "pl", "nl", "uk", "es", "zh"}

var (
	ErrAppManifestInvalid = errors.New("invalid app manifest")
	// ErrStoredClientUnreadable wraps a stored client the server cannot
	// decode (no app row, a bad manifest or permission set).
	ErrStoredClientUnreadable = errors.New("stored OAuth client unreadable")
	errAppOriginInvalid       = errors.New("invalid app origin")
)

var appIconPattern = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)

type AppManifest struct {
	Version      int               `json:"version"`
	Name         string            `json:"name"`
	Names        map[string]string `json:"names,omitempty"`
	Description  string            `json:"description,omitempty"`
	Descriptions map[string]string `json:"descriptions,omitempty"`
	Logo         string            `json:"logo,omitempty"`
	Icon         string            `json:"icon,omitempty"`
	Website      string            `json:"website,omitempty"`
	Permissions  []string          `json:"permissions"`
	Page         string            `json:"page"`
	// Issuers lists the Econumo servers the app works with; nil means any.
	Issuers []string `json:"issuers,omitempty"`
	// Offline: the app keeps its code in the browser and serves the reset
	// page. Not a permission, so no approval covers it.
	Offline bool `json:"offline,omitempty"`
	// DataDeletion is the path Econumo posts to when a user's data must go.
	// Not a permission either: the request carries no access.
	DataDeletion string `json:"dataDeletion,omitempty"`
	// MCP is the path of the app's own MCP server. Not a permission: a change
	// asks for no new approval.
	MCP string `json:"mcp,omitempty"`
}

const (
	AppManifestIssuersMax = 10
	AppIssuerMaxBytes     = 200
)

// CanonicalIssuer is an Econumo server's origin as a manifest lists it:
// https (http only on a loopback host), lower case, no default port, no path.
func CanonicalIssuer(raw string) (string, bool) {
	o, err := normalizeAppOrigin(raw, false)
	return o, err == nil
}

func validAppIssuer(v string) bool {
	if len(v) > AppIssuerMaxBytes || strings.Contains(v, "*") || !strings.Contains(v, "://") {
		return false
	}
	o, ok := CanonicalIssuer(v)
	return ok && o == v
}

// AllowsIssuer reports whether the app works with the server whose canonical
// origin is issuer: always when the manifest lists no issuers.
func (m AppManifest) AllowsIssuer(issuer string) bool { return IssuersAllow(m.Issuers, issuer) }

func IssuersAllow(issuers []string, issuer string) bool {
	return issuers == nil || issuer != "" && slices.Contains(issuers, issuer)
}

// ParseAppManifest is lenient where forward compatibility needs it (unknown
// fields, translations for languages Econumo does not ship, an icon it cannot
// show are dropped) and strict on everything that reaches consent or a URL.
func ParseAppManifest(data []byte) (AppManifest, error) {
	return parseAppManifest(data, false)
}

// ParseAppManifestAllowingHTTP also takes a plain http website, for an app
// installed by address while ECONUMO_APPS_ALLOW_HTTP is on.
func ParseAppManifestAllowingHTTP(data []byte) (AppManifest, error) {
	return parseAppManifest(data, true)
}

func parseAppManifest(data []byte, allowHTTP bool) (AppManifest, error) {
	if len(data) > AppManifestMaxBytes {
		return AppManifest{}, fmt.Errorf("%w: document too large", ErrAppManifestInvalid)
	}
	var m AppManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return AppManifest{}, fmt.Errorf("%w: %v", ErrAppManifestInvalid, err)
	}
	m.Name = CleanAppText(m.Name)
	m.Description = CleanAppText(m.Description)
	m.Names = cleanAppTranslations(m.Names)
	m.Descriptions = cleanAppTranslations(m.Descriptions)
	if !appIconPattern.MatchString(m.Icon) {
		m.Icon = ""
	}
	if err := m.validate(allowHTTP); err != nil {
		return AppManifest{}, err
	}
	m.Permissions = m.Asks("").Requested.Names()
	return m, nil
}

func cleanAppTranslations(in map[string]string) map[string]string {
	var out map[string]string
	for lang, v := range in {
		v = CleanAppText(v)
		if v == "" || !slices.Contains(AppManifestLanguages, lang) {
			continue
		}
		if out == nil {
			out = make(map[string]string, len(in))
		}
		out[lang] = v
	}
	return out
}

func (m AppManifest) Validate() error { return m.validate(false) }

func (m AppManifest) validate(allowHTTP bool) error {
	invalid := func(what string) error { return fmt.Errorf("%w: %s", ErrAppManifestInvalid, what) }
	if m.Version != AppManifestVersion {
		return invalid("version")
	}
	if m.Name == "" || utf8.RuneCountInString(m.Name) > AppNameMax {
		return invalid("name")
	}
	for _, v := range m.Names {
		if utf8.RuneCountInString(v) > AppNameMax {
			return invalid("names")
		}
	}
	if utf8.RuneCountInString(m.Description) > AppDescriptionMax {
		return invalid("description")
	}
	for _, v := range m.Descriptions {
		if utf8.RuneCountInString(v) > AppDescriptionMax {
			return invalid("descriptions")
		}
	}
	if _, err := ParseRequestedPermissions(m.Permissions); err != nil {
		return invalid("permissions")
	}
	if !ValidAppFramePath(m.Page) {
		return invalid("page")
	}
	if m.Logo != "" && !ValidAppPath(m.Logo) {
		return invalid("logo")
	}
	// The URL is built as origin + path, so a query or fragment has no place.
	if m.DataDeletion != "" && (!ValidAppPath(m.DataDeletion) || strings.ContainsAny(m.DataDeletion, "?#")) {
		return invalid("dataDeletion")
	}
	if m.MCP != "" && !validAppMCPPath(m.MCP) {
		return invalid("mcp")
	}
	if m.Website != "" && !validAppWebsite(m.Website, allowHTTP) {
		return invalid("website")
	}
	if m.Issuers != nil {
		if len(m.Issuers) == 0 || len(m.Issuers) > AppManifestIssuersMax {
			return invalid("issuers")
		}
		for i, v := range m.Issuers {
			if !validAppIssuer(v) || slices.Contains(m.Issuers[:i], v) {
				return invalid("issuers")
			}
		}
	}
	return nil
}

// AppWebsiteMaxBytes caps the manifest's website link, as the app address is
// capped where a user types it.
const AppWebsiteMaxBytes = 2048

func validAppWebsite(raw string, allowHTTP bool) bool {
	if len(raw) > AppWebsiteMaxBytes {
		return false
	}
	if strings.ContainsFunc(raw, isAppInvisible) || strings.Contains(raw, `\`) {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Host == "" {
		return false
	}
	switch u.Scheme {
	case "https":
		return true
	case "http":
		return allowHTTP || isAppLoopbackHost(u.Hostname())
	}
	return false
}

func (m AppManifest) LocalizedName(lang string) string {
	if v := m.Names[lang]; v != "" {
		return v
	}
	return m.Name
}

func (m AppManifest) LocalizedDescription(lang string) string {
	if v := m.Descriptions[lang]; v != "" {
		return v
	}
	return m.Description
}

// Asks is what the manifest asks of a user at origin. A stored copy is read
// without validation: one whose list does not parse asks for nothing, which no
// approval covers.
func (m AppManifest) Asks(origin string) AppPermissions {
	requested, err := ParseRequestedPermissions(m.Permissions)
	if err != nil {
		requested = ""
	}
	return AppPermissions{Origin: origin, Requested: requested}
}

// ValidAppPath accepts a path on the app's own origin: it must not be able to
// name another host, climb out of its directory (also when percent-encoded) or
// smuggle control or bidi characters into the URL the shell builds.
func ValidAppPath(p string) bool {
	if len(p) > AppPathMax || !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") {
		return false
	}
	if strings.Contains(p, `\`) || HasAppInvisible(p) {
		return false
	}
	path := p
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	unescaped, err := url.PathUnescape(path)
	if err != nil || HasAppInvisible(unescaped) {
		return false
	}
	// A server or proxy that decodes once more would turn %252e%252e into "..".
	if twice, err := url.PathUnescape(unescaped); err == nil && hasDotDotSegment(twice) {
		return false
	}
	return !hasDotDotSegment(path) && !hasDotDotSegment(unescaped) && !strings.Contains(unescaped, `\`)
}

// ValidAppFramePath is ValidAppPath for a path the frame opens (the page, a
// notification's path): none may lie under /.well-known/, where the reset page
// is, so that no service worker ever needs a scope that holds it.
func ValidAppFramePath(p string) bool {
	return ValidAppPath(p) && !underWellKnown(p)
}

var appMCPPathPattern = regexp.MustCompile(`^/[A-Za-z0-9._~/-]+$`)

// validAppMCPPath is stricter than ValidAppPath: OAuth compares the address as
// exact text, so a client must have nothing in it to normalize or encode.
func validAppMCPPath(p string) bool {
	return len(p) <= AppPathMax && appMCPPathPattern.MatchString(p) && path.Clean(p) == p && !underWellKnown(p)
}

// underWellKnown reads the path decoded once and, if that decodes again,
// twice, each cleaned by path.Clean.
func underWellKnown(p string) bool {
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	reserved := func(s string) bool {
		c := path.Clean(s)
		return c == "/.well-known" || strings.HasPrefix(c, "/.well-known/")
	}
	once, err := url.PathUnescape(p)
	if err != nil || reserved(once) {
		return true
	}
	twice, err := url.PathUnescape(once)
	return err == nil && reserved(twice)
}

func hasDotDotSegment(p string) bool {
	return slices.Contains(strings.Split(p, "/"), "..")
}

// NormalizeAppOrigin turns what a user typed (an https URL or a bare host)
// into the canonical origin an app is keyed by.
func NormalizeAppOrigin(raw string) (string, error) {
	return normalizeAppOrigin(raw, false)
}

// NormalizeAppOriginAllowingHTTP also takes plain http on any host, for a
// server with ECONUMO_APPS_ALLOW_HTTP on.
func NormalizeAppOriginAllowingHTTP(raw string) (string, error) {
	return normalizeAppOrigin(raw, true)
}

func normalizeAppOrigin(raw string, allowHTTP bool) (string, error) {
	invalid := errAppOriginInvalid
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsFunc(s, isAppInvisible) || strings.Contains(s, `\`) {
		return "", invalid
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.User != nil || u.Opaque != "" {
		return "", invalid
	}
	host := strings.ToLower(u.Hostname())
	if !validAppHost(host) {
		return "", invalid
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		host = ip.String()
	}
	var defaultPort int
	switch u.Scheme {
	case "https":
		defaultPort = 443
	case "http":
		if !allowHTTP && !isAppLoopbackHost(host) {
			return "", invalid
		}
		defaultPort = 80
	default:
		return "", invalid
	}
	hostPort := host
	if strings.Contains(host, ":") {
		hostPort = "[" + host + "]"
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", invalid
		}
		if n != defaultPort {
			hostPort += ":" + strconv.Itoa(n)
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return "", invalid
	}
	return u.Scheme + "://" + hostPort, nil
}

func validAppHost(host string) bool {
	if host == "" {
		return false
	}
	if net.ParseIP(host) != nil {
		return true
	}
	for label := range strings.SplitSeq(host, ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return false
			}
		}
	}
	return true
}

func isAppLoopbackHost(h string) bool { return h == "localhost" || h == "127.0.0.1" || h == "::1" }

// AppOriginNeedsHTTPAllowance reports a canonical origin that an app installed
// by address may use only while ECONUMO_APPS_ALLOW_HTTP is on: plain http, or
// a host naming this machine or an address the fetch guard refuses
// (netaddr.Public). It reads the origin alone, never DNS, so an https name
// that resolves to a private address is not caught here; the fetch guard
// refuses that one while the switch is off. A name a browser reads as an IPv4
// address (its last label a number, as in 127.1 or 0x7f000001) counts as one
// that needs the allowance.
func AppOriginNeedsHTTPAllowance(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil {
		return true
	}
	if u.Scheme != "https" {
		return true
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return endsInANumber(host)
	}
	return !netaddr.Public(ip)
}

// endsInANumber is the WHATWG URL host rule that sends a name to the IPv4
// parser: a last label of decimal digits or 0x and hex digits.
func endsInANumber(host string) bool {
	last := host[strings.LastIndexByte(strings.TrimSuffix(host, "."), '.')+1:]
	last = strings.TrimSuffix(last, ".")
	if hex, ok := strings.CutPrefix(last, "0x"); ok {
		return strings.Trim(hex, "0123456789abcdef") == ""
	}
	return last != "" && strings.Trim(last, "0123456789") == ""
}

// isAppInvisible also takes the line and paragraph separators: a renderer may
// break a line at them, which would break the fixed layout of a message.
func isAppInvisible(r rune) bool {
	return unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp)
}

// HasAppInvisible reports a control, format or line or paragraph separator
// character in s, or U+FFFD (what is left of invalid UTF-8).
func HasAppInvisible(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return isAppInvisible(r) || r == utf8.RuneError })
}

// CleanAppText strips control and format runes (bidi overrides, zero-width
// characters) so an app cannot disguise its name on the consent screen.
func CleanAppText(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if isAppInvisible(r) {
			return -1
		}
		return r
	}, s))
}

// AppPermissions is the consent-bearing part of a manifest: the snapshot a
// user approves and every later check compares against.
type AppPermissions struct {
	Origin    string
	Requested PermissionSet
}

// covered is the one rule of both approvals, the user's and the operator's: the
// same snapshot, every required permission granted, nothing unrequested granted.
func covered(approved AppPermissions, granted PermissionSet, want AppPermissions) bool {
	return want.Requested != "" && approved == want && granted.Contains(want.Requested.Required()) &&
		want.Requested.Contains(granted)
}

type AppLogo struct {
	Type string
	Data []byte
}

func (l AppLogo) DataURL() string {
	return "data:" + l.Type + ";base64," + base64.StdEncoding.EncodeToString(l.Data)
}

type OAuthClientApp struct {
	Origin     string
	Manifest   AppManifest
	HasLogo    bool
	FetchedAt  time.Time
	CheckedAt  *time.Time
	Preinstall *AppPreinstall // legacy; nil once migration:materialize-app-preinstalls ran
}

// AppPreinstall is the standing approval the removed app:preinstall stored for
// every user without an install row: the permissions the manifest asked for
// and those it grants. Read only to turn it into install rows.
type AppPreinstall struct {
	Origin             string
	Requested, Granted PermissionSet
	At                 time.Time
}

// Covers reports whether the operator approved exactly these manifest
// permissions; any change to them voids it.
func (p *AppPreinstall) Covers(want AppPermissions) bool {
	return p != nil && covered(AppPermissions{Origin: p.Origin, Requested: p.Requested}, p.Granted, want)
}

type FetchedApp struct {
	Origin   string
	Manifest AppManifest
	Logo     *AppLogo
	// OfflineUnknown: the manifest says offline, but the reset page gave no
	// answer; Manifest.Offline is false until the stored value decides.
	OfflineUnknown bool
}

type OAuthAppInstall struct {
	UserID, ClientID     vo.Id
	State                string
	Approved             *AppPermissions // set iff State == AppInstallApproved
	ApprovalID           *vo.Id
	ApprovedAt           *time.Time
	LauncherText         string
	CreatedAt, UpdatedAt time.Time
	NotifySend           bool
	NotifyDot            bool
	NotifyStatus         bool
	NotifySendSince      *time.Time // nil: no bound
	// Granted is what the approval grants of Approved.Requested.
	Granted PermissionSet
	// ApprovedByOperator: written by the operator's app:install.
	ApprovedByOperator bool
	// ConnectedOrigin is the origin the app last signed the user in at ("" when
	// never): approval changes, consent resets and uninstalls keep it.
	ConnectedOrigin string
}

const (
	AppDataDeletionUninstalled = "uninstalled"
	AppDataDeletionUserDeleted = "user_deleted"
)

// AppDataDeletionMaxAttempts: a request is given up after this attempt.
const AppDataDeletionMaxAttempts = 15

// AppDataDeletion is a stored request for an app's server to delete a user's
// data. TokenHash is the live attempt's lease ("" between attempts).
type AppDataDeletion struct {
	ID, ClientID, UserID vo.Id
	Issuer               string
	Origin               string
	URL                  string
	Reason               string
	TokenHash            string
	Confirmed            bool
	Attempts             int
	NextAttemptAt        time.Time
	ClaimedUntil         time.Time
	CreatedAt            time.Time
}

func (in *OAuthAppInstall) NotifySwitches() AppNotificationSettings {
	return AppNotificationSettings{Send: in.NotifySend, Dot: in.NotifyDot, Status: in.NotifyStatus}
}

// Covers reports whether the approval lets the app open under the manifest's
// permissions p, an optional one withheld or not.
func (i *OAuthAppInstall) Covers(p AppPermissions) bool {
	return i != nil && i.State == AppInstallApproved && i.Approved != nil && covered(*i.Approved, i.Granted, p)
}

// GrantApp is an OAuth grant's client; AppOrigin is "" when the client is not
// embeddable. Name is the app name the audit log records.
type GrantApp struct {
	ClientID  vo.Id
	AppOrigin string
	IsGlobal  bool
	Name      string
	Issuers   []string // the manifest's issuers; nil means any server
	// UserID, Scope and Live are the grant's own.
	UserID vo.Id
	Scope  TokenScope
	Live   bool
	// Current: an app grant whose install is approved under the grant's
	// approval id. Granted is that approval's set, "" unless Current.
	Current bool
	Granted PermissionSet
}

type VisibleApp struct {
	Client  OAuthClient
	Logo    *AppLogo
	Install *OAuthAppInstall
}
