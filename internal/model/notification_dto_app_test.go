package model

import (
	"errors"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/shared/errs"
)

func wantAppField(t *testing.T, err error, key, message string) {
	t.Helper()
	if key == "" {
		if err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
		return
	}
	var v *errs.ValidationError
	if !errors.As(err, &v) {
		t.Fatalf("err = %v, want a validation error", err)
	}
	if len(v.Fields) != 1 || v.Fields[0].Key != key || v.Fields[0].Message != message {
		t.Fatalf("fields = %+v, want %s: %q", v.Fields, key, message)
	}
}

const (
	msgID      = "Id must be 1 to 200 characters"
	msgEmpty   = "Text must not be empty"
	msgLong    = "Text must be at most 200 characters"
	msgControl = "Text must not contain control characters"
	msgPath    = "Path is not valid"
	msgExpiry  = "Expiry is not valid"
)

func TestSendAppNotificationRequest_Validate(t *testing.T) {
	ok := func() SendAppNotificationRequest {
		return SendAppNotificationRequest{ID: "rent-2026-12", Text: "Rent is due tomorrow"}
	}
	for _, tc := range []struct {
		name    string
		edit    func(r *SendAppNotificationRequest)
		key     string
		message string
	}{
		{name: "minimal", edit: func(*SendAppNotificationRequest) {}},
		{name: "every field", edit: func(r *SendAppNotificationRequest) {
			r.Path, r.ExpiresAt = ptrTo("/bills/7?x=1#y"), ptrTo("2026-12-20 09:00:00")
		}},
		{name: "id empty", edit: func(r *SendAppNotificationRequest) { r.ID = "" }, key: "id", message: msgID},
		{name: "id of spaces is kept as given", edit: func(r *SendAppNotificationRequest) { r.ID = "  " }},
		{name: "id of 200 code points", edit: func(r *SendAppNotificationRequest) { r.ID = strings.Repeat("ä", 200) }},
		{name: "id of 201 code points", edit: func(r *SendAppNotificationRequest) { r.ID = strings.Repeat("ä", 201) }, key: "id", message: msgID},
		{name: "id with U+0000", edit: func(r *SendAppNotificationRequest) { r.ID = "a\x00b" }, key: "id", message: msgID},
		{name: "id with U+FFFD", edit: func(r *SendAppNotificationRequest) { r.ID = "a�b" }, key: "id", message: msgID},
		{name: "id with invalid UTF-8", edit: func(r *SendAppNotificationRequest) { r.ID = "a\xffb" }, key: "id", message: msgID},
		{name: "id with a line separator", edit: func(r *SendAppNotificationRequest) { r.ID = "a\u2028b" }, key: "id", message: msgID},
		{name: "id with a paragraph separator", edit: func(r *SendAppNotificationRequest) { r.ID = "a\u2029b" }, key: "id", message: msgID},
		{name: "text empty", edit: func(r *SendAppNotificationRequest) { r.Text = "" }, key: "text", message: msgEmpty},
		{name: "text blank", edit: func(r *SendAppNotificationRequest) { r.Text = "   " }, key: "text", message: msgEmpty},
		{name: "text a tab", edit: func(r *SendAppNotificationRequest) { r.Text = "\t" }, key: "text", message: msgEmpty},
		{name: "text of 200 astral code points", edit: func(r *SendAppNotificationRequest) { r.Text = strings.Repeat("😀", 200) }},
		{name: "text of 201 code points", edit: func(r *SendAppNotificationRequest) { r.Text = strings.Repeat("a", 201) }, key: "text", message: msgLong},
		{name: "text with a bidi override", edit: func(r *SendAppNotificationRequest) { r.Text = "invoice\u202egnp.exe" }, key: "text", message: msgControl},
		{name: "text with a zero-width space", edit: func(r *SendAppNotificationRequest) { r.Text = "a\u200bb" }, key: "text", message: msgControl},
		{name: "text with a newline", edit: func(r *SendAppNotificationRequest) { r.Text = "a\nLow balance" }, key: "text", message: msgControl},
		{name: "text with U+FFFD", edit: func(r *SendAppNotificationRequest) { r.Text = "a�b" }, key: "text", message: msgControl},
		{name: "text with a line separator", edit: func(r *SendAppNotificationRequest) { r.Text = "a\u2028Low balance" }, key: "text", message: msgControl},
		{name: "text with a paragraph separator", edit: func(r *SendAppNotificationRequest) { r.Text = "a\u2029Low balance" }, key: "text", message: msgControl},
		{name: "text with invalid UTF-8", edit: func(r *SendAppNotificationRequest) { r.Text = "a\xffb" }, key: "text", message: msgControl},
		{name: "text with a literal URL", edit: func(r *SendAppNotificationRequest) { r.Text = "See https://example.com/x" }},
		{name: "text with a family emoji", edit: func(r *SendAppNotificationRequest) { r.Text = "Family \U0001f468\u200d\U0001f469\u200d\U0001f467" }},
		{name: "text with a profession emoji", edit: func(r *SendAppNotificationRequest) { r.Text = "\U0001f469\u200d\U0001f4bb at work" }},
		{name: "text with a rainbow flag", edit: func(r *SendAppNotificationRequest) { r.Text = "\U0001f3f3\ufe0f\u200d\U0001f308" }},
		{name: "text of a zero-width joiner only", edit: func(r *SendAppNotificationRequest) { r.Text = "\u200d" }, key: "text", message: msgEmpty},
		{name: "text of a variation selector only", edit: func(r *SendAppNotificationRequest) { r.Text = "\ufe0f" }, key: "text", message: msgEmpty},
		{name: "text of joiners, selectors and spaces", edit: func(r *SendAppNotificationRequest) { r.Text = " \u200d\ufe00 \ufe0f\u200d " }, key: "text", message: msgEmpty},
		{name: "text of fillers only", edit: func(r *SendAppNotificationRequest) { r.Text = "\u3164\u2800 \u115f" }, key: "text", message: msgEmpty},
		{name: "text with a Hangul filler", edit: func(r *SendAppNotificationRequest) { r.Text = "a\u3164b" }, key: "text", message: msgControl},
		{name: "text with a Hangul choseong filler", edit: func(r *SendAppNotificationRequest) { r.Text = "a\u115fb" }, key: "text", message: msgControl},
		{name: "text with a Hangul jungseong filler", edit: func(r *SendAppNotificationRequest) { r.Text = "a\u1160b" }, key: "text", message: msgControl},
		{name: "text with a halfwidth Hangul filler", edit: func(r *SendAppNotificationRequest) { r.Text = "a\uffa0b" }, key: "text", message: msgControl},
		{name: "text of halfwidth Hangul fillers only", edit: func(r *SendAppNotificationRequest) { r.Text = "\uffa0 \uffa0" }, key: "text", message: msgEmpty},
		{name: "text with a braille blank", edit: func(r *SendAppNotificationRequest) { r.Text = "a\u2800b" }, key: "text", message: msgControl},
		{name: "id with a tab", edit: func(r *SendAppNotificationRequest) { r.ID = "a\tb" }, key: "id", message: msgID},
		{name: "id with a bidi override", edit: func(r *SendAppNotificationRequest) { r.ID = "a\u202eb" }, key: "id", message: msgID},
		{name: "id with a zero-width space", edit: func(r *SendAppNotificationRequest) { r.ID = "a\u200bb" }, key: "id", message: msgID},
		{name: "id with a zero-width joiner", edit: func(r *SendAppNotificationRequest) { r.ID = "a\u200db" }, key: "id", message: msgID},
		{name: "id with DEL", edit: func(r *SendAppNotificationRequest) { r.ID = "a\x7fb" }, key: "id", message: msgID},
		{name: "id with a Hangul filler", edit: func(r *SendAppNotificationRequest) { r.ID = "a\u3164b" }, key: "id", message: msgID},
		{name: "id with a halfwidth Hangul filler", edit: func(r *SendAppNotificationRequest) { r.ID = "a\uffa0b" }, key: "id", message: msgID},
		{name: "id with a braille blank", edit: func(r *SendAppNotificationRequest) { r.ID = "a\u2800b" }, key: "id", message: msgID},
		{name: "path with a zero-width joiner", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo("/a\u200db") }, key: "path", message: msgPath},
		{name: "path with a Hangul filler", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo("/a\u3164b") }, key: "path", message: msgPath},
		{name: "path with a Hangul jungseong filler in the query", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo("/a?x=\u1160") }, key: "path", message: msgPath},
		{name: "path with an escaped Hangul filler", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo("/a%E3%85%A4b") }, key: "path", message: msgPath},
		{name: "path with an escaped halfwidth Hangul filler", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo("/a%EF%BE%A0b") }, key: "path", message: msgPath},
		{name: "path that does not decode, hiding an escaped filler", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo("/a?x=%E3%85%A4&y=%zz") }, key: "path", message: msgPath},
		{name: "path with a bad escape in the fragment", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo("/a#%zz") }, key: "path", message: msgPath},
		{name: "path with an escaped control character in the query", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo("/a?x=%0A") }, key: "path", message: msgPath},
		{name: "path with an escaped bidi override in the query", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo("/a?x=%E2%80%AE") }, key: "path", message: msgPath},
		{name: "path with an escaped line separator in the fragment", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo("/a#%E2%80%A8") }, key: "path", message: msgPath},
		{name: "path with an escaped filler in the fragment", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo("/a#%E3%85%A4") }, key: "path", message: msgPath},
		{name: "path with escaped invalid UTF-8 in the query", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo("/a?x=%FF") }, key: "path", message: msgPath},
		{name: "path with an encoded accent in the query", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo("/a?q=caf%C3%A9") }},
		{name: "path with an encoded space in the query", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo("/a?x=%20y") }},
		{name: "path with an escaped braille blank in the query", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo("/a?x=%e2%a0%80") }, key: "path", message: msgPath},
		{name: "path under /.well-known/", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo("/.well-known/econumo-reset.html") }, key: "path", message: msgPath},
		{name: "path under an escaped /.well-known/", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo("/%252ewell-known/x") }, key: "path", message: msgPath},
		{name: "path named well-known", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo("/a/.well-known") }},
		{name: "path null", edit: func(r *SendAppNotificationRequest) { r.Path = nil }},
		{name: "path empty", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo("") }, key: "path", message: msgPath},
		{name: "path protocol-relative", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo("//evil.test") }, key: "path", message: msgPath},
		{name: "path with a scheme", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo("https://x") }, key: "path", message: msgPath},
		{name: "path with a backslash", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo(`/a\b`) }, key: "path", message: msgPath},
		{name: "path of 201 bytes", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo("/" + strings.Repeat("a", 200)) }, key: "path", message: msgPath},
		{name: "path with a line separator", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo("/a\u2028b") }, key: "path", message: msgPath},
		{name: "path with a paragraph separator in the query", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo("/a?x=\u2029") }, key: "path", message: msgPath},
		{name: "path with an escaped line separator", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo("/a%E2%80%A8b") }, key: "path", message: msgPath},
		{name: "path with an escaped paragraph separator", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo("/a%e2%80%a9b") }, key: "path", message: msgPath},
		{name: "path with U+FFFD", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo("/a\ufffdb") }, key: "path", message: msgPath},
		{name: "path with an escaped invalid byte", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo("/a%FFb") }, key: "path", message: msgPath},
		{name: "path with invalid UTF-8", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo("/a\xffb") }, key: "path", message: msgPath},
		{name: "path of 200 bytes", edit: func(r *SendAppNotificationRequest) { r.Path = ptrTo("/" + strings.Repeat("a", 199)) }},
		{name: "expiry null", edit: func(r *SendAppNotificationRequest) { r.ExpiresAt = nil }},
		{name: "expiry empty", edit: func(r *SendAppNotificationRequest) { r.ExpiresAt = ptrTo("") }, key: "expiresAt", message: msgExpiry},
		{name: "expiry in another layout", edit: func(r *SendAppNotificationRequest) { r.ExpiresAt = ptrTo("2026-12-20T09:00:00Z") }, key: "expiresAt", message: msgExpiry},
		{name: "expiry not a date", edit: func(r *SendAppNotificationRequest) { r.ExpiresAt = ptrTo("2026-13-40 09:00:00") }, key: "expiresAt", message: msgExpiry},
		{name: "expiry with a fraction of a second", edit: func(r *SendAppNotificationRequest) { r.ExpiresAt = ptrTo("2026-12-20 09:00:00.5") }, key: "expiresAt", message: msgExpiry},
		{name: "expiry with surrounding spaces", edit: func(r *SendAppNotificationRequest) { r.ExpiresAt = ptrTo(" 2026-12-20 09:00:00 ") }, key: "expiresAt", message: msgExpiry},
		{name: "expiry with a leading space", edit: func(r *SendAppNotificationRequest) { r.ExpiresAt = ptrTo(" 2026-12-20 09:00:00") }, key: "expiresAt", message: msgExpiry},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := ok()
			tc.edit(&r)
			wantAppField(t, r.Validate(), tc.key, tc.message)
		})
	}
}

func TestClearAppNotificationRequest_Validate(t *testing.T) {
	for _, tc := range []struct {
		id  string
		bad bool
	}{
		{id: "rent-2026-12"},
		{id: " "},
		{id: strings.Repeat("ä", 200)},
		{id: "", bad: true},
		{id: strings.Repeat("ä", 201), bad: true},
		{id: "a\x00b", bad: true},
		{id: "a�b", bad: true},
		{id: "a\u2028b", bad: true},
		{id: "a\u2029b", bad: true},
		{id: "a\tb", bad: true},
		{id: "a\u202eb", bad: true},
		{id: "a\u200bb", bad: true},
		{id: "a\u3164b", bad: true},
	} {
		key := ""
		if tc.bad {
			key = "id"
		}
		wantAppField(t, ClearAppNotificationRequest{ID: tc.id}.Validate(), key, msgID)
	}
}

func TestHasAppInvisible(t *testing.T) {
	for s, want := range map[string]bool{
		"plain text": false, "ünïcödé 😀": false, "a\tb": true, "a\u200db": true, "a\u202eb": true,
		"a�b": true, "a\xffb": true, "a\x7fb": true,
		"a\u2028b": true, "a\u2029b": true, "a\u0085b": true,
	} {
		if got := HasAppInvisible(s); got != want {
			t.Errorf("HasAppInvisible(%q) = %v, want %v", s, got, want)
		}
	}
}
