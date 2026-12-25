package apiparity

import "regexp"

// uuidV7Re matches a version-7 UUID (the version nibble after the 2nd dash is
// '7'). Every CREATE endpoint mints a fresh server-side vo.NewId() (UUIDv7,
// time+random based) and ignores the client-supplied id (which is only the
// idempotency operation key). Those generated ids legitimately differ per run
// and per engine — they are NOT a parity property — so they are redacted before
// comparison. The fixed fixture ids (and the USD currency id) are deliberately
// NOT v7, so they survive normalization and remain strictly compared.
var uuidV7Re = regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-7[0-9a-fA-F]{3}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`)

// NormalizeParity redacts server-generated UUIDv7 ids, the generate-invite
// connection code, and freshly minted bearer tokens so the comparison focuses
// on everything else (names, positions, amounts, timestamps, ordering,
// envelope shape). Invite codes and tokens are fresh crypto-random per run —
// like the generated UUIDv7 ids, they legitimately differ per engine run and
// are not a parity property. All other bytes are compared strictly.
func NormalizeParity(b []byte) string {
	s := uuidV7Re.ReplaceAllString(string(b), "<generated-uuid>")
	s = tokenRe.ReplaceAllString(s, "<token>")
	s = handoffRe.ReplaceAllString(s, "${1}t=<handoff-token>")
	s = inviteCodeRe.ReplaceAllString(s, `"code":"<invite-code>"`)
	s = oauthParamRe.ReplaceAllString(s, "${1}<random>")
	s = telegramStartRe.ReplaceAllString(s, "${1}<start-code>")
	s = appCodeRe.ReplaceAllString(s, `"code":"<app-code>"`)
	s = sealedConnectionRe.ReplaceAllString(s, `"ciphertext":"<sealed-connection>"`)
	return oauthFlowRe.ReplaceAllString(s, `"flow":"<oauth-flow>"`)
}

var (
	datetimeRe = regexp.MustCompile(`\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}`)
	dateRe     = regexp.MustCompile(`\d{4}-\d{2}-\d{2}`)
	tokenRe    = regexp.MustCompile(`eco_(ses|pat|oat)_[A-Za-z0-9_-]{43}`)

	// inviteCodeRe redacts generate-invite's freshly-minted connection code — a
	// 5-hex-char string with per-character randomized case
	// (connection.GenerateConnectionCode), not a UUID, so uuidV7Re alone
	// would leave it in place. Anchored to the "code" JSON field so it can't
	// eat any other field (e.g. a 3-letter currency "code").
	inviteCodeRe = regexp.MustCompile(`"code":"[0-9A-Fa-f]{5}"`)

	// handoffRe redacts the billing-handoff assertion in create-billing-link's
	// URL. Its signature covers an exp derived from the wall clock, so it
	// differs every run — like the bearer tokens above, and for the same reason.
	// The rest of the URL (scheme, host, path, for, lang) stays strictly
	// compared. Anchored to a query-parameter boundary: without the [?&] a bare
	// `t=` would also match inside substrings like `format=v1.2` or
	// `amount=1.5`, silently redacting strictly-compared golden content.
	handoffRe = regexp.MustCompile(`([?&])t=[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`)

	// oauthParamRe redacts the per-request state/nonce/PKCE code_challenge
	// values oidc.RandomToken mints for every authorization URL — 43-char
	// base64url tokens (32 random bytes, RawURLEncoding), fresh every run —
	// and the authorization-server code approve-authorization puts in its
	// redirect (same shape).
	// state additionally carries a leading "web."/"desktop."/"app." display-hint
	// prefix (see start in internal/oauth/start.go), which is also redacted so
	// the golden doesn't pin which client a scenario used.
	oauthParamRe = regexp.MustCompile(`([?&](?:state|nonce|code_challenge|code)=)(?:web\.|desktop\.|app\.)?[A-Za-z0-9_-]{43}`)

	// oauthFlowRe redacts the per-flow secret start-login/start-link returns —
	// the same 43-char base64url shape as the parameters above, fresh every run.
	oauthFlowRe = regexp.MustCompile(`"flow":"[A-Za-z0-9_-]{43}"`)

	// telegramStartRe redacts only the start code of start-channel-link's
	// t.me deep link (32 random bytes, base64url); the bot name stays compared.
	telegramStartRe = regexp.MustCompile(`(https://t\.me/[A-Za-z0-9_]+\?start=)[A-Za-z0-9_-]{43}`)

	// appCodeRe redacts issue-app-code's one-time code (32 random bytes,
	// base64url); the invite code's 5 characters never match it.
	// Every encryption of a stored bridge connection is different.
	sealedConnectionRe = regexp.MustCompile(`"ciphertext":"v1\.[A-Za-z0-9_-]+"`)

	appCodeRe = regexp.MustCompile(`"code":"[A-Za-z0-9_-]{43}"`)
)

// NormalizeGolden makes a response body stable across runs AND engines: the
// parity redaction (UUIDv7 and the generate-invite response code, both via
// NormalizeParity) plus clock-derived datetimes/dates and bearer tokens. Everything
// else — field names, amounts, names, ordering, envelope shape, validation
// messages — is compared byte-for-byte against the golden.
func NormalizeGolden(b []byte) string {
	s := NormalizeParity(b)
	s = datetimeRe.ReplaceAllString(s, "<datetime>")
	s = dateRe.ReplaceAllString(s, "<date>")
	return s
}
