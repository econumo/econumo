// Package apiparity holds the shared API scenario catalogue: an ordered set of
// HTTP call sequences replayed against the REAL production handler
// (server.BuildAPI). Two consumers: the untagged sqlite smoke suite in this
// package (golden files, every `make go-test`) and the build-tagged enginecompare
// parity suite (sqlite-vs-pgsql byte equality, `make test`).
package apiparity

import (
	"net/url"
	"testing"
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
	// PAT), "read" (the owner's read-scoped OAuth token), "appwrite" (the
	// owner's write token of the Notes app; seed it with SeedAppWriteTokens),
	// "fullpat" (the owner's full-scope PAT; seed it with SeedFullPAT), or ""
	// (public/no token).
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

	// Setup, when set, runs against the harness right before the request: for
	// state no API call can create (a Telegram pairing the bot would make).
	Setup func(t *testing.T, h *Harness)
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
	return opts
}

var catalogue []Scenario

// register adds a scenario to the shared catalogue. Each scenario file calls it
// from its own init(), so the registration order matches source order across
// the package's files.
func register(s Scenario) { catalogue = append(catalogue, s) }

// Catalogue returns every registered scenario, in registration order.
func Catalogue() []Scenario { return catalogue }
