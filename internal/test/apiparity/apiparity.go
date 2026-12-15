// Package apiparity holds the shared API scenario catalogue: an ordered set of
// HTTP call sequences replayed against the REAL production handler
// (server.BuildAPI). Two consumers: the untagged sqlite smoke suite in this
// package (golden files, every `make go-test`) and the build-tagged enginecompare
// parity suite (sqlite-vs-pgsql byte equality, `make test`).
package apiparity

import (
	"encoding/json"
	"fmt"
	"net/url"
	"testing"
	"time"
)

// Call is one request in a scenario plus a label for diff messages.
type Call struct {
	Label string // unique within a scenario; prefix "err:" marks an expected-non-2xx call

	Method string // "GET" | "POST"
	Path   string // "/api/v1/…", MAY carry a query string

	// GoldenPath, when set, is what the golden records instead of Path: a
	// request that must name the current month (get-transaction-list's
	// periodStart) would otherwise bake today's date into the golden.
	GoldenPath string

	// PathID, when set, is appended to Path as the call runs: the id a
	// CaptureIDInto of an earlier call filled in (Path ends at "?id="). The
	// golden records Path without it, since a generated id is not stable.
	PathID *string

	// Auth selects which seeded user's token to attach: "owner", "guest",
	// "readonly" (the lapsed-trial user), "ingest" (the owner's ingest-scoped
	// PAT), "read" (the owner's read-scoped OAuth token, with no grant), "app"
	// (the owner's app token of the Notes app, granted read write import; seed
	// it with SeedAppTokens), "appread" (the owner's app token of the Reader
	// app, granted read; SeedAppReadToken), "appredirectread" (the owner's
	// redirect-flow read token of the Notes client; SeedAppRedirectReadToken),
	// "fullpat" (the owner's full-scope PAT; seed it with SeedFullPAT),
	// "appnotify" (the owner's app token of the Alerts app, granted read and
	// notifications; seed it with SeedApprovedNotifyingApp), "appai" (the
	// owner's app token of the Assistant app, granted read and ai;
	// SeedApprovedAIApp), "appreadonly" (the readonly user's app token of the
	// Notes app; SeedAppTokens), "" (public/no token), in a WithWebPush
	// harness "owner2" (the owner's second session) or "pat" (the owner's
	// other full-scope PAT), and in a WithPendingShares harness "share_guest"
	// (an accepted guest-role share of SharedAccount), "share_pending" (an
	// unaccepted share of it) or "mcp" (the owner's mcp-scoped OAuth token).
	Auth string

	Body any // JSON-marshalled when non-nil

	// Form is a form-encoded POST body (content type
	// application/x-www-form-urlencoded) — for endpoints that only accept a
	// provider's form_post callback (e.g. Apple's). When Form != nil it wins
	// over Body.
	Form url.Values

	// For non-JSON requests (multipart import). When RawBody != nil it wins over
	// Body/Form.
	RawBody     []byte
	ContentType string

	// CaptureIDInto, when set, is filled by Replay with the server-generated
	// entity id ("data.item.id" in this call's response) once the call
	// completes. Every CREATE endpoint treats the client-supplied "id" as an
	// idempotency operation key only and mints a fresh UUIDv7 for the entity
	// (see normalize.go's uuidV7Re doc comment) — so a later call in the same
	// scenario that must act on the just-created entity references the target
	// of this pointer (e.g. as a *string Body value, which json.Marshal
	// dereferences) rather than the client-supplied operation id.
	CaptureIDInto *string
	// CapturePath, when set, makes CaptureIDInto read this dot path of the
	// response instead ("data.snapshots.1.id": a number indexes an array),
	// for an id the response nests deeper than data.item.id.
	CapturePath string

	// IdempotencyKey is sent as the Idempotency-Key header; empty sends none.
	IdempotencyKey string
	// ExpectStatus, when non-zero, replaces the default status check (2xx, or
	// non-2xx for an "err:" label) with an exact one.
	ExpectStatus int
	// ExpectResourceID and ExpectNoResourceID assert the raw response's
	// resourceId (a replay answer's additive field) before ids are normalised.
	ExpectResourceID   *string
	ExpectNoResourceID bool

	// Setup, when set, runs against the harness right before the request: for
	// state no API call can create (a Telegram pairing the bot would make).
	Setup func(t *testing.T, h *Harness)
	// Check, when set, asserts on the raw response before normalisation, for
	// a property the redacted golden cannot show.
	Check func(t *testing.T, body []byte)
}

// expectationFailures lists every unmet Expect* field against a raw response.
func (c Call) expectationFailures(status int, body []byte) []string {
	var out []string
	if c.ExpectStatus != 0 && status != c.ExpectStatus {
		out = append(out, fmt.Sprintf("status %d, want %d", status, c.ExpectStatus))
	}
	if c.ExpectResourceID == nil && !c.ExpectNoResourceID {
		return out
	}
	var env struct {
		ResourceID *string `json:"resourceId"`
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return append(out, fmt.Sprintf("body is not a JSON object: %v", err))
	}
	_ = json.Unmarshal(body, &env)
	if c.ExpectResourceID != nil && (env.ResourceID == nil || *env.ResourceID != *c.ExpectResourceID) {
		got := "<absent>"
		if env.ResourceID != nil {
			got = *env.ResourceID
		}
		out = append(out, fmt.Sprintf("resourceId %s, want %s", got, *c.ExpectResourceID))
	}
	if _, present := raw["resourceId"]; c.ExpectNoResourceID && present {
		out = append(out, fmt.Sprintf("resourceId %s, want none", raw["resourceId"]))
	}
	return out
}

// Scenario returns the ordered list of calls to replay. Calls is a func (not a
// static slice) so a scenario can build a body referencing freshly-generated ids
// if needed; most just return a literal list.
type Scenario struct {
	Name  string
	Calls func() []Call
	// Telegram runs the scenario with a fake Telegram bot (WithTelegram).
	Telegram bool
	// AppsUserInstallOff runs the scenario with ECONUMO_APPS_USER_INSTALL off
	// (WithAppsUserInstallOff); the harness otherwise lets users install apps.
	AppsUserInstallOff bool
	// AppsOff runs the scenario with ECONUMO_APPS off (WithAppsOff); the
	// harness otherwise has embedded apps on.
	AppsOff bool
	// WebPush runs the scenario with web push offered (WithWebPush).
	WebPush bool
	// PendingShares seeds the share_guest, share_pending and mcp callers (WithPendingShares).
	PendingShares bool
	// NoPullProviders runs with SimpleFIN and every bridge off (WithoutPullProviders).
	NoPullProviders bool
	// Clock, when non-zero, is the instant the server runs at instead of
	// ClockTime (WithClock).
	Clock time.Time
	// AppAI runs the scenario with the deterministic AI provider of the app
	// AI routes (WithAppAI); without it the server has no AI.
	AppAI bool
}

// HarnessOptions are the NewHarness options this scenario needs.
func (s Scenario) HarnessOptions() []HarnessOption {
	var opts []HarnessOption
	if s.Telegram {
		opts = append(opts, WithTelegram())
	}
	if s.AppsUserInstallOff {
		opts = append(opts, WithAppsUserInstallOff())
	}
	if s.AppsOff {
		opts = append(opts, WithAppsOff())
	}
	if s.WebPush {
		opts = append(opts, WithWebPush())
	}
	if s.PendingShares {
		opts = append(opts, WithPendingShares())
	}
	if s.NoPullProviders {
		opts = append(opts, WithoutPullProviders())
	}
	if !s.Clock.IsZero() {
		opts = append(opts, WithClock(s.Clock))
	}
	if s.AppAI {
		opts = append(opts, WithAppAI())
	}
	return opts
}

var catalogue []Scenario

// register adds a scenario to the shared catalogue. Each scenario file calls it
// from its own init(), so the registration order matches source order across
// the package's files.
func register(s Scenario) { catalogue = append(catalogue, s) }

// Catalogue returns every registered scenario, in registration order.
func Catalogue() []Scenario { return catalogue }
