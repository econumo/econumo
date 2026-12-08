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
		{name: "text with a bidi override", edit: func(r *SendAppNotificationRequest) { r.Text = "invoice‮gnp.exe" }, key: "text", message: msgControl},
		{name: "text with a zero-width space", edit: func(r *SendAppNotificationRequest) { r.Text = "a​b" }, key: "text", message: msgControl},
		{name: "text with a newline", edit: func(r *SendAppNotificationRequest) { r.Text = "a\nLow balance" }, key: "text", message: msgControl},
		{name: "text with U+FFFD", edit: func(r *SendAppNotificationRequest) { r.Text = "a�b" }, key: "text", message: msgControl},
		{name: "text with a line separator", edit: func(r *SendAppNotificationRequest) { r.Text = "a\u2028Low balance" }, key: "text", message: msgControl},
		{name: "text with a paragraph separator", edit: func(r *SendAppNotificationRequest) { r.Text = "a\u2029Low balance" }, key: "text", message: msgControl},
		{name: "text with invalid UTF-8", edit: func(r *SendAppNotificationRequest) { r.Text = "a\xffb" }, key: "text", message: msgControl},
		{name: "text with a literal URL", edit: func(r *SendAppNotificationRequest) { r.Text = "See https://example.com/x" }},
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
		"plain text": false, "ünïcödé 😀": false, "a\tb": true, "a‍b": true, "a‮b": true,
		"a�b": true, "a\xffb": true, "a\x7fb": true,
		"a\u2028b": true, "a\u2029b": true, "a\u0085b": true,
	} {
		if got := HasAppInvisible(s); got != want {
			t.Errorf("HasAppInvisible(%q) = %v, want %v", s, got, want)
		}
	}
}
