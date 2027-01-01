package model

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	msgBlank   = "This value should not be blank."
	msgUUID    = "This value is not a valid UUID."
	msgTooLong = "This value is too long."
	msgFormat  = "This value is not valid."
	msgChoice  = "The value you selected is not a valid choice."
)

type appFieldWant struct {
	key, code, msg string
}

type validatable interface{ Validate() error }

func assertAppValidation(t *testing.T, name string, req validatable, want *appFieldWant) {
	t.Helper()
	err := req.Validate()
	if want == nil {
		if err != nil {
			t.Errorf("%s: Validate() = %v, want nil", name, err)
		}
		return
	}
	var ve *errs.ValidationError
	if !errors.As(err, &ve) {
		t.Errorf("%s: Validate() = %v, want a ValidationError", name, err)
		return
	}
	if ve.Msg != "Validation failed" || len(ve.Fields) != 1 {
		t.Errorf("%s: got %q with fields %+v, want one field", name, ve.Msg, ve.Fields)
		return
	}
	f := ve.Fields[0]
	if f.Key != want.key || f.Code != want.code || f.Message != want.msg {
		t.Errorf("%s: field = %+v, want %+v", name, f, *want)
	}
}

func TestPreviewAppRequest_Validate(t *testing.T) {
	cases := []struct {
		name string
		req  PreviewAppRequest
		want *appFieldWant
	}{
		{"valid", PreviewAppRequest{URL: "share.example.test"}, nil},
		{"blank", PreviewAppRequest{URL: ""}, &appFieldWant{"url", errs.CodeIsBlank, msgBlank}},
		{"spaces", PreviewAppRequest{URL: "  "}, &appFieldWant{"url", errs.CodeIsBlank, msgBlank}},
		{"too long", PreviewAppRequest{URL: "https://a.test/" + strings.Repeat("a", 2048)}, &appFieldWant{"url", errs.CodeTooLong, msgTooLong}},
		{"ftp", PreviewAppRequest{URL: "ftp://x.test"}, &appFieldWant{"url", errs.CodeInvalidFormat, msgFormat}},
		{"http is the service's call", PreviewAppRequest{URL: "http://192.168.1.5:8206"}, nil},
	}
	for _, c := range cases {
		assertAppValidation(t, c.name, c.req, c.want)
	}
}

func TestInstallAppRequest_Validate(t *testing.T) {
	id := vo.NewId().String()
	cases := []struct {
		name string
		req  InstallAppRequest
		want *appFieldWant
	}{
		{"by id", InstallAppRequest{ID: id}, nil},
		{"by url read", InstallAppRequest{URL: "x.test", Permissions: []string{"read"}}, nil},
		{"by url granting notifications", InstallAppRequest{URL: "x.test", Permissions: []string{"read", "write", "notifications"},
			Grant: []string{"notifications"}}, nil},
		{"empty", InstallAppRequest{}, &appFieldWant{"url", errs.CodeIsBlank, msgBlank}},
		{"both", InstallAppRequest{ID: id, URL: "x.test"}, &appFieldWant{"id", errs.CodeInvalidFormat, msgFormat}},
		{"bad id", InstallAppRequest{ID: "nope"}, &appFieldWant{"id", errs.CodeInvalidUUID, msgUUID}},
		{"bad url", InstallAppRequest{URL: "ftp://x.test", Permissions: []string{"read"}}, &appFieldWant{"url", errs.CodeInvalidFormat, msgFormat}},
		// A list that does not parse is the service's manifest_changed, not a field error.
		{"no permissions", InstallAppRequest{URL: "x.test"}, nil},
		{"granting a required permission", InstallAppRequest{URL: "x.test", Permissions: []string{"read", "write"}, Grant: []string{"write"}},
			&appFieldWant{"grant", errs.CodeInvalidChoice, msgChoice}},
		{"granting an unlisted permission", InstallAppRequest{URL: "x.test", Permissions: []string{"read"}, Grant: []string{"notifications"}},
			&appFieldWant{"grant", errs.CodeInvalidChoice, msgChoice}},
		{"granting an unknown name", InstallAppRequest{URL: "x.test", Permissions: []string{"read", "admin"}, Grant: []string{"admin"}},
			&appFieldWant{"grant", errs.CodeInvalidChoice, msgChoice}},
		{"http url is the service's call", InstallAppRequest{URL: "http://x.test", Permissions: []string{"read"}}, nil},
		{"http url leaves grant to the service", InstallAppRequest{URL: "http://x.test", Grant: []string{"write"}}, nil},
	}
	for _, c := range cases {
		assertAppValidation(t, c.name, c.req, c.want)
	}
}

func TestAppURLFieldError(t *testing.T) {
	for _, raw := range []string{"http://x.test", "http://192.168.1.5:8206", "ftp://x.test"} {
		assertAppValidation(t, raw, appURLErr{raw}, &appFieldWant{"url", errs.CodeInvalidFormat, msgFormat})
	}
	for _, raw := range []string{"x.test", "https://192.168.1.5", "http://localhost:8206"} {
		assertAppValidation(t, raw, appURLErr{raw}, nil)
	}
}

type appURLErr struct{ raw string }

func (r appURLErr) Validate() error { return AppURLFieldError("url", r.raw) }

func TestAppIDRequest_Validate(t *testing.T) {
	assertAppValidation(t, "valid", AppIDRequest{ID: vo.NewId().String()}, nil)
	assertAppValidation(t, "blank", AppIDRequest{}, &appFieldWant{"id", errs.CodeIsBlank, msgBlank})
	assertAppValidation(t, "nope", AppIDRequest{ID: "nope"}, &appFieldWant{"id", errs.CodeInvalidUUID, msgUUID})
}

func TestMoveAppRequest_Validate(t *testing.T) {
	id, after, bad, blank := vo.NewId().String(), vo.NewId().String(), "nope", ""
	cases := []struct {
		name string
		req  MoveAppRequest
		want *appFieldWant
	}{
		{"to the front", MoveAppRequest{ID: id, FolderID: &id}, nil},
		{"after a row", MoveAppRequest{ID: id, AfterID: &after, FolderID: &id}, nil},
		{"no id", MoveAppRequest{FolderID: &id}, &appFieldWant{"id", errs.CodeIsBlank, msgBlank}},
		{"bad id", MoveAppRequest{ID: bad, FolderID: &id}, &appFieldWant{"id", errs.CodeInvalidUUID, msgUUID}},
		{"out of its folder", MoveAppRequest{ID: id}, nil},
		{"out of its folder, a bad anchor", MoveAppRequest{ID: id, AfterID: &bad}, &appFieldWant{"afterId", errs.CodeInvalidUUID, msgUUID}},
		{"blank folder", MoveAppRequest{ID: id, FolderID: &blank}, &appFieldWant{"folderId", errs.CodeIsBlank, msgBlank}},
		{"bad folder", MoveAppRequest{ID: id, FolderID: &bad}, &appFieldWant{"folderId", errs.CodeInvalidUUID, msgUUID}},
		{"bad anchor", MoveAppRequest{ID: id, AfterID: &bad, FolderID: &id}, &appFieldWant{"afterId", errs.CodeInvalidUUID, msgUUID}},
		{"blank anchor", MoveAppRequest{ID: id, AfterID: &blank, FolderID: &id}, &appFieldWant{"afterId", errs.CodeInvalidUUID, msgUUID}},
	}
	for _, c := range cases {
		assertAppValidation(t, c.name, c.req, c.want)
	}
}

func TestApproveAppRequest_Validate(t *testing.T) {
	id := vo.NewId().String()
	cases := []struct {
		name string
		req  ApproveAppRequest
		want *appFieldWant
	}{
		{"valid", ApproveAppRequest{ID: id, Origin: "https://a.test", Permissions: []string{"read"}}, nil},
		{"withholding notifications", ApproveAppRequest{ID: id, Origin: "https://a.test", Permissions: []string{"read", "notifications"}, Grant: []string{}}, nil},
		{"bad id", ApproveAppRequest{ID: "nope", Origin: "https://a.test"}, &appFieldWant{"id", errs.CodeInvalidUUID, msgUUID}},
		{"no origin", ApproveAppRequest{ID: id, Origin: ""}, &appFieldWant{"origin", errs.CodeIsBlank, msgBlank}},
		{"bad origin", ApproveAppRequest{ID: id, Origin: "ftp://a.test"}, &appFieldWant{"origin", errs.CodeInvalidFormat, msgFormat}},
		{"http origin is the service's call", ApproveAppRequest{ID: id, Origin: "http://a.test", Permissions: []string{"read"}}, nil},
		{"http origin leaves grant to the service", ApproveAppRequest{ID: id, Origin: "http://a.test", Grant: []string{"read"}}, nil},
		{"http origin with a bad id", ApproveAppRequest{ID: "nope", Origin: "http://a.test"}, &appFieldWant{"id", errs.CodeInvalidUUID, msgUUID}},
		{"bad grant", ApproveAppRequest{ID: id, Origin: "https://a.test", Permissions: []string{"read"}, Grant: []string{"read"}},
			&appFieldWant{"grant", errs.CodeInvalidChoice, msgChoice}},
	}
	for _, c := range cases {
		assertAppValidation(t, c.name, c.req, c.want)
	}
}

func TestSetAppOrderRequest_Validate(t *testing.T) {
	ids := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = vo.NewId().String()
		}
		return out
	}
	dup := ids(2)
	dup = append(dup, strings.ToUpper(dup[0]))
	cases := []struct {
		name string
		req  SetAppOrderRequest
		want *appFieldWant
	}{
		{"empty", SetAppOrderRequest{}, nil},
		{"installed cap plus official apps", SetAppOrderRequest{IDs: ids(51)}, nil},
		{"max", SetAppOrderRequest{IDs: ids(200)}, nil},
		{"too many", SetAppOrderRequest{IDs: ids(201)}, &appFieldWant{"ids", errs.CodeTooLong, msgTooLong}},
		{"bad uuid", SetAppOrderRequest{IDs: []string{vo.NewId().String(), "nope"}}, &appFieldWant{"ids", errs.CodeInvalidUUID, msgUUID}},
		{"duplicate", SetAppOrderRequest{IDs: dup}, &appFieldWant{"ids", errs.CodeInvalidFormat, msgFormat}},
	}
	for _, c := range cases {
		assertAppValidation(t, c.name, c.req, c.want)
	}
}

func TestIssueAppCodeRequest_Validate(t *testing.T) {
	id := vo.NewId().String()
	cases := []struct {
		name string
		req  IssueAppCodeRequest
		want *appFieldWant
	}{
		{"valid", IssueAppCodeRequest{ID: id, CodeChallenge: "abc", Origin: "https://a.test"}, nil},
		{"no id", IssueAppCodeRequest{CodeChallenge: "abc", Origin: "https://a.test"}, &appFieldWant{"id", errs.CodeIsBlank, msgBlank}},
		{"bad id", IssueAppCodeRequest{ID: "nope", CodeChallenge: "abc", Origin: "https://a.test"}, &appFieldWant{"id", errs.CodeInvalidUUID, msgUUID}},
		{"no challenge", IssueAppCodeRequest{ID: id, CodeChallenge: "", Origin: "https://a.test"}, &appFieldWant{"codeChallenge", errs.CodeIsBlank, msgBlank}},
		{"no origin", IssueAppCodeRequest{ID: id, CodeChallenge: "abc"}, &appFieldWant{"origin", errs.CodeIsBlank, msgBlank}},
	}
	for _, c := range cases {
		assertAppValidation(t, c.name, c.req, c.want)
	}
}

func TestSetAppLauncherRequest_Validate(t *testing.T) {
	forty := strings.Repeat("я", AppLauncherTextMax)
	assertAppValidation(t, "empty", SetAppLauncherRequest{}, nil)
	assertAppValidation(t, "forty", SetAppLauncherRequest{Text: forty}, nil)
	assertAppValidation(t, "forty plus invisibles", SetAppLauncherRequest{Text: forty + "\n‮"}, nil)
	assertAppValidation(t, "forty one", SetAppLauncherRequest{Text: forty + "я"}, &appFieldWant{"text", errs.CodeTooLong, msgTooLong})
}

func TestSetAppPermissionsRequest_Validate(t *testing.T) {
	id := vo.NewId().String()
	on, off := true, false
	cases := []struct {
		name string
		req  SetAppPermissionsRequest
		want *appFieldWant
	}{
		{"blank id", SetAppPermissionsRequest{Permission: "ai", On: &on}, &appFieldWant{"id", errs.CodeIsBlank, msgBlank}},
		{"bad id", SetAppPermissionsRequest{ID: "nope", Permission: "ai", On: &on}, &appFieldWant{"id", errs.CodeInvalidUUID, msgUUID}},
		{"notifications on", SetAppPermissionsRequest{ID: id, Permission: "notifications", On: &on}, nil},
		{"ai off", SetAppPermissionsRequest{ID: id, Permission: "ai", On: &off}, nil},
		{"on missing", SetAppPermissionsRequest{ID: id, Permission: "ai"}, &appFieldWant{"on", errs.CodeIsBlank, msgBlank}},
		{"no permission", SetAppPermissionsRequest{ID: id, On: &on}, &appFieldWant{"permission", errs.CodeInvalidChoice, msgChoice}},
		{"a required permission", SetAppPermissionsRequest{ID: id, Permission: "read", On: &off}, &appFieldWant{"permission", errs.CodeInvalidChoice, msgChoice}},
		{"an unknown name", SetAppPermissionsRequest{ID: id, Permission: "admin", On: &on}, &appFieldWant{"permission", errs.CodeInvalidChoice, msgChoice}},
	}
	for _, c := range cases {
		assertAppValidation(t, c.name, c.req, c.want)
	}
	for body, want := range map[string]*appFieldWant{
		`{"id":"` + id + `","permission":"ai"}`:            {"on", errs.CodeIsBlank, msgBlank},
		`{"id":"` + id + `","permission":"ai","on":null}`:  {"on", errs.CodeIsBlank, msgBlank},
		`{"id":"` + id + `","permission":"ai","on":false}`: nil,
	} {
		var req SetAppPermissionsRequest
		if err := json.Unmarshal([]byte(body), &req); err != nil {
			t.Fatal(err)
		}
		assertAppValidation(t, body, req, want)
	}
}
