package authserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	authrepo "github.com/econumo/econumo/internal/authserver/repo"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

var (
	listClient  = vo.MustParseId("0190b0bb-0000-7000-8000-00000000c001")
	listClient2 = vo.MustParseId("0190b0bb-0000-7000-8000-00000000c002")
	listGrant   = vo.MustParseId("0190b0bb-0000-7000-8000-00000000a001")
)

func actID(n int) vo.Id {
	return vo.MustParseId(fmt.Sprintf("0190b0bb-0000-7000-8000-%012x", n))
}

type fakeVisibility struct {
	ids   map[vo.Id][]vo.Id
	calls int
}

func (f *fakeVisibility) AvailableAccountIDs(_ context.Context, userID vo.Id) ([]vo.Id, error) {
	f.calls++
	return f.ids[userID], nil
}

type listEnv struct {
	s     *Service
	db    *dbtest.DB
	repo  *authrepo.ActivityRepo
	creds *fakeCreds
	vis   *fakeVisibility
	user  vo.Id
	tok   vo.Id
}

func newListEnv(t *testing.T, now time.Time) *listEnv {
	t.Helper()
	s, creds, clock, db := newTestServiceDB(t)
	clock.t = now
	repo := authrepo.NewActivityRepo(db.Engine, db.TX)
	vis := &fakeVisibility{ids: map[vo.Id][]vo.Id{}}
	s.SetActivity(repo, vis)
	e := &listEnv{s: s, db: db, repo: repo, creds: creds, vis: vis}
	e.user, e.tok = e.newViewer(t)
	return e
}

func (e *listEnv) newViewer(t *testing.T) (vo.Id, vo.Id) {
	t.Helper()
	user := newUser(t, e.db, fixture.User{})
	tok := vo.NewId()
	if e.creds.liveSessions == nil {
		e.creds.liveSessions = map[vo.Id]bool{}
	}
	e.creds.liveSessions[tok] = true
	return user, tok
}

// row is a write transaction/added by listClient; its app name labels it.
func (e *listEnv) row(n int, at time.Time) model.AppActivityRow {
	return model.AppActivityRow{
		ID: actID(n), UserID: e.user, ClientID: listClient, GrantID: listGrant, AppName: fmt.Sprintf("r%d", n), Source: activity.SourceApp,
		Subject: activity.SubjectTransaction, Verb: activity.VerbAdded, Kind: activity.KindWrite,
		Outcome: activity.OutcomeOK, Count: 1, OccurredAt: at,
	}
}

func (e *listEnv) read(n int, at time.Time) model.AppActivityRow {
	r := e.row(n, at)
	r.AppName = "Notes"
	r.Verb = activity.VerbRead
	r.Kind = activity.KindRead
	return r
}

func (e *listEnv) write(t *testing.T, rows ...model.AppActivityRow) {
	t.Helper()
	if err := e.repo.WriteActivity(context.Background(), rows); err != nil {
		t.Fatal(err)
	}
}

func (e *listEnv) list(t *testing.T, c context.Context, appID, cursor string) *model.GetAppActivityListResult {
	t.Helper()
	res, err := e.s.ListAppActivity(c, e.user, e.tok, model.GetAppActivityListRequest{AppID: appID, Cursor: cursor})
	if err != nil {
		t.Fatalf("ListAppActivity: %v", err)
	}
	return res
}

// walk lists every page and returns the items' labels.
func (e *listEnv) walk(t *testing.T, c context.Context, label func(model.AppActivityItem) string) [][]string {
	t.Helper()
	var pages [][]string
	cursor := ""
	for range 20 {
		res := e.list(t, c, "", cursor)
		var page []string
		for _, it := range res.Items {
			page = append(page, label(it))
		}
		pages = append(pages, page)
		if res.NextCursor == nil {
			return pages
		}
		cursor = *res.NextCursor
	}
	t.Fatal("paging did not end")
	return nil
}

func byName(it model.AppActivityItem) string { return it.AppName }

func describe(it model.AppActivityItem) string {
	return fmt.Sprintf("%s|%s|%s/%s|%s|%s|%d", it.Type, it.AppName, it.Subject, it.Verb, it.Day, it.At, it.Count)
}

func flatten(pages [][]string) []string {
	var out []string
	for _, p := range pages {
		out = append(out, p...)
	}
	return out
}

func inZone(t *testing.T, name string) context.Context {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return reqctx.WithExplicitLocation(context.Background(), loc)
}

func wantCursorInvalid(t *testing.T, err error, what string) {
	t.Helper()
	v, ok := errs.AsValidation(err)
	if !ok || v.MsgCode != errs.CodeAuthServerActivityCursorInvalid || v.Msg != "This list changed. Load it again." {
		t.Fatalf("%s: err = %v, want the coded cursor error", what, err)
	}
}

func cursorFields(t *testing.T, cursor string) map[string]any {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

var listNow = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

func at(h, m int) time.Time { return time.Date(2026, 12, 7, h, m, 0, 0, time.UTC) }

type failingActivityRepo struct{ ActivityRepository }

func (failingActivityRepo) ActivityWatermark(context.Context, vo.Id) (vo.Id, bool, error) {
	panic("read before the session check")
}
func (failingActivityRepo) ActivityClients(context.Context, vo.Id) ([]model.AppActivityApp, error) {
	panic("read before the session check")
}
func (failingActivityRepo) ListActivity(context.Context, model.AppActivityQuery) ([]model.AppActivityEntry, error) {
	panic("read before the session check")
}

func TestListAppActivity_SessionOnly(t *testing.T) {
	s, creds, _, user := newTestService(t)
	s.SetActivity(failingActivityRepo{}, &fakeVisibility{})
	// Any token IsLiveSession refuses (a personal or OAuth token, a revoked
	// session); apiparity's full-pat call covers a real full-scope PAT.
	notSession := vo.NewId()
	creds.liveSessions = map[vo.Id]bool{}
	for _, cursor := range []string{"", "%%not-a-cursor%%"} {
		_, err := s.ListAppActivity(context.Background(), user, notSession, model.GetAppActivityListRequest{AppID: "abc", Cursor: cursor})
		var u *errs.UnauthorizedError
		if !errors.As(err, &u) || u.Msg != "Invalid access token" {
			t.Fatalf("cursor %q: err = %v, want the frozen 401", cursor, err)
		}
	}
}

func TestListAppActivity_WritesAndSummaries(t *testing.T) {
	e := newListEnv(t, listNow)
	refused := e.read(5, at(10, 30))
	refused.Outcome = activity.OutcomeRefused
	e.write(t, e.row(1, at(9, 0)), e.row(2, at(9, 10)), e.read(3, at(8, 0)), e.read(4, at(10, 0)), refused, e.read(6, at(11, 0)))

	res := e.list(t, context.Background(), "", "")
	if res.Timezone != "UTC" || res.NextCursor != nil || len(res.Items) != 3 {
		t.Fatalf("res = %+v", res)
	}
	s := res.Items[0]
	if s.Type != "reads" || s.Count != 4 || s.Counts == nil || *s.Counts != (model.AppActivityCounts{OK: 3, Refused: 1}) ||
		s.Outcome != nil || s.Link != nil || s.At != "2026-12-07 11:00:00" || s.Day != "2026-12-07" ||
		s.Subject != "transaction" || s.Verb != "read" || s.ClientID != listClient.String() {
		t.Fatalf("summary = %+v", s)
	}
	for i, name := range []string{"r2", "r1"} {
		w := res.Items[i+1]
		if w.Type != "write" || w.AppName != name || w.Outcome == nil || *w.Outcome != "ok" || w.Counts != nil || w.Count != 1 ||
			w.Subject != "transaction" || w.Verb != "added" || w.Day != "2026-12-07" {
			t.Fatalf("write %d = %+v", i, w)
		}
	}
	if res.Items[1].At != "2026-12-07 09:10:00" {
		t.Fatalf("write at = %s", res.Items[1].At)
	}
}

func TestListAppActivity_SummaryNameIsLatest(t *testing.T) {
	e := newListEnv(t, listNow)
	old, renamed := e.read(1, at(8, 0)), e.read(2, at(9, 0))
	old.AppName, renamed.AppName = "Old", "New"
	e.write(t, old, renamed)
	res := e.list(t, context.Background(), "", "")
	if len(res.Items) != 1 || res.Items[0].AppName != "New" {
		t.Fatalf("items = %+v", res.Items)
	}
	if len(res.Apps) != 1 || res.Apps[0] != (model.AppActivityApp{ID: listClient, Name: "New", Source: activity.SourceApp}) {
		t.Fatalf("apps = %+v", res.Apps)
	}
}

func TestListAppActivity_DSTDayBoundaries(t *testing.T) {
	e := newListEnv(t, time.Date(2026, 3, 30, 12, 0, 0, 0, time.UTC))
	utc := func(d, h, m int) time.Time { return time.Date(2026, 3, d, h, m, 0, 0, time.UTC) }
	e.write(t, e.read(1, utc(28, 22, 30)), e.read(2, utc(28, 23, 30)), e.read(3, utc(29, 21, 30)), e.read(4, utc(29, 22, 30)))
	days := func(res *model.GetAppActivityListResult) []string {
		var out []string
		for _, it := range res.Items {
			out = append(out, fmt.Sprintf("%s:%d", it.Day, it.Count))
		}
		return out
	}

	res := e.list(t, inZone(t, "Europe/Berlin"), "", "")
	if got, want := days(res), []string{"2026-03-30:1", "2026-03-29:2", "2026-03-28:1"}; !slices.Equal(got, want) || res.Timezone != "Europe/Berlin" {
		t.Fatalf("Berlin days = %v (%s), want %v", got, res.Timezone, want)
	}
	if res.Items[1].At != "2026-03-29 23:30:00" {
		t.Fatalf("day 29 at = %s", res.Items[1].At)
	}

	res = e.list(t, context.Background(), "", "")
	if got, want := days(res), []string{"2026-03-29:2", "2026-03-28:2"}; !slices.Equal(got, want) || res.Timezone != "UTC" {
		t.Fatalf("UTC days = %v (%s), want %v", got, res.Timezone, want)
	}
}

// America/Santiago's 2026-09-06 starts at 01:00 local (04:00 UTC): midnight
// does not exist there.
func TestListAppActivity_DSTMidnightGap(t *testing.T) {
	e := newListEnv(t, time.Date(2026, 9, 7, 15, 0, 0, 0, time.UTC))
	e.write(t, e.read(1, time.Date(2026, 9, 6, 3, 30, 0, 0, time.UTC)), e.read(2, time.Date(2026, 9, 6, 4, 30, 0, 0, time.UTC)))
	res := e.list(t, inZone(t, "America/Santiago"), "", "")
	var got []string
	for _, it := range res.Items {
		got = append(got, it.Day+" "+it.At)
	}
	want := []string{"2026-09-06 2026-09-06 01:30:00", "2026-09-05 2026-09-05 23:30:00"}
	if !slices.Equal(got, want) {
		t.Fatalf("items = %v, want %v", got, want)
	}
}

func TestListAppActivity_Ties(t *testing.T) {
	e := newListEnv(t, listNow)
	e.s.activityPageSize = 2
	for n := 1; n <= 5; n++ {
		e.write(t, e.row(n, at(9, 0)))
	}
	got := e.walk(t, context.Background(), byName)
	want := [][]string{{"r5", "r4"}, {"r3", "r2"}, {"r1"}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("pages = %v, want %v", got, want)
	}
}

func TestListAppActivity_ArrivalsDuringPagingStayOut(t *testing.T) {
	e := newListEnv(t, listNow)
	e.s.activityPageSize = 2
	for n := 1; n <= 5; n++ {
		e.write(t, e.row(n, at(9, n)))
	}
	c := context.Background()
	first := e.list(t, c, "", "")
	if len(first.Items) != 2 || first.Items[0].AppName != "r5" || first.NextCursor == nil {
		t.Fatalf("page 1 = %+v", first.Items)
	}
	late, older := e.row(6, at(9, 30)), e.row(7, at(9, 2).Add(30*time.Second))
	late.AppName, older.AppName = "F", "G"
	e.write(t, late, older)

	second := e.list(t, c, "", *first.NextCursor)
	if second.NextCursor == nil {
		t.Fatal("page 2 has no next cursor")
	}
	third := e.list(t, c, "", *second.NextCursor)
	var rest []string
	for _, it := range append(second.Items, third.Items...) {
		rest = append(rest, it.AppName)
	}
	if !slices.Equal(rest, []string{"r3", "r2", "r1"}) || third.NextCursor != nil {
		t.Fatalf("pages 2 and 3 = %v", rest)
	}

	fresh := flatten(e.walk(t, c, byName))
	if !slices.Equal(fresh, []string{"F", "r5", "r4", "r3", "G", "r2", "r1"}) {
		t.Fatalf("fresh walk = %v", fresh)
	}
}

func TestListAppActivity_CursorBinding(t *testing.T) {
	e := newListEnv(t, listNow)
	e.s.activityPageSize = 1
	for n := 1; n <= 3; n++ {
		e.write(t, e.row(n, at(9, n)))
	}
	c := context.Background()
	page := e.list(t, c, "", "")
	if page.NextCursor == nil {
		t.Fatal("no cursor")
	}
	cursor := *page.NextCursor
	if next := e.list(t, c, "", cursor); len(next.Items) != 1 || next.Items[0].AppName != "r2" {
		t.Fatalf("same request = %+v", next.Items)
	}

	other, otherTok := e.newViewer(t)
	_, err := e.s.ListAppActivity(c, other, otherTok, model.GetAppActivityListRequest{Cursor: cursor})
	wantCursorInvalid(t, err, "another user")
	_, err = e.s.ListAppActivity(c, e.user, e.tok, model.GetAppActivityListRequest{AppID: listClient.String(), Cursor: cursor})
	wantCursorInvalid(t, err, "another appId")
	_, err = e.s.ListAppActivity(inZone(t, "Europe/Berlin"), e.user, e.tok, model.GetAppActivityListRequest{Cursor: cursor})
	wantCursorInvalid(t, err, "another timezone")
	_, err = e.s.ListAppActivity(c, e.user, e.tok, model.GetAppActivityListRequest{Cursor: "garbage"})
	wantCursorInvalid(t, err, "garbage")
}

func TestListAppActivity_CursorStrict(t *testing.T) {
	e := newListEnv(t, listNow)
	e.s.activityPageSize = 1
	for n := 1; n <= 3; n++ {
		e.write(t, e.row(n, at(9, n)))
	}
	c := context.Background()
	app := listClient.String()
	page := e.list(t, c, app, "")
	if page.NextCursor == nil {
		t.Fatal("no cursor")
	}
	valid := *page.NextCursor
	if fields := cursorFields(t, valid); len(fields) != 7 || fields["v"] != float64(1) || fields["a"] != app || fields["z"] != "UTC" {
		t.Fatalf("cursor fields = %v", fields)
	}
	parsed, ok := decodeActivityCursor(valid)
	if !ok || encodeActivityCursor(parsed) != valid {
		t.Fatal("the issued cursor does not round-trip")
	}
	// Each case differs from the issued cursor in one way only, keeping the
	// production key order, so it fails on that check and not on the
	// byte-for-byte comparison of a re-ordered encoding.
	with := func(edit func(*activityCursor)) string {
		c := parsed
		edit(&c)
		return encodeActivityCursor(c)
	}
	raw, _ := base64.RawURLEncoding.DecodeString(valid)
	rawEdit := func(old, new string) string {
		if !strings.Contains(string(raw), old) {
			t.Fatalf("%s not in %s", old, raw)
		}
		return base64.RawURLEncoding.EncodeToString([]byte(strings.Replace(string(raw), old, new, 1)))
	}
	cases := map[string]string{
		"not base64url":   strings.TrimRight(base64.StdEncoding.EncodeToString(append(raw, 0xfb, 0xff)), "="),
		"padded":          valid + "==",
		"json array":      base64.RawURLEncoding.EncodeToString([]byte(`["v",1]`)),
		"v 2":             with(func(c *activityCursor) { c.V = 2 }),
		"i not a uuid":    with(func(c *activityCursor) { c.I = "row-3" }),
		"w upper case":    with(func(c *activityCursor) { c.W = strings.ToUpper(c.W) }),
		"t RFC 3339":      with(func(c *activityCursor) { c.T = "2026-12-07T10:00:00Z" }),
		"t year 0":        with(func(c *activityCursor) { c.T = "0000-01-01 00:00:00" }),
		"t day 0":         with(func(c *activityCursor) { c.T = "2026-12-00 10:00:00" }),
		"t second 60":     with(func(c *activityCursor) { c.T = "2026-12-07 23:59:60" }),
		"a in other case": with(func(c *activityCursor) { c.A = strings.ToUpper(c.A) }),
		"w a number":      rawEdit(`"w":"`+parsed.W+`"`, `"w":5`),
		"a null":          rawEdit(`"a":"`+app+`"`, `"a":null`),
		"extra field":     rawEdit(`"v":1,`, `"v":1,"x":"1",`),
		"key case":        rawEdit(`"z":`, `"Z":`),
		"spaces":          base64.RawURLEncoding.EncodeToString(append([]byte(" "), raw...)),
	}
	if _, ok := decodeActivityCursor(cases["a in other case"]); !ok {
		t.Fatal("the other-case cursor must be well formed, refused only by the binding check")
	}
	for name, cursor := range cases {
		_, err := e.s.ListAppActivity(c, e.user, e.tok, model.GetAppActivityListRequest{AppID: app, Cursor: cursor})
		wantCursorInvalid(t, err, name)
	}
	if next := e.list(t, c, app, valid); len(next.Items) != 1 {
		t.Fatalf("the valid cursor = %+v", next.Items)
	}

	// Only the size cap refuses this one: an appId as long as the caller likes
	// names no client, and the cursor is otherwise well formed and bound.
	long := strings.Repeat("x", 800)
	oversized := with(func(c *activityCursor) { c.A = long })
	if len(oversized) <= activityCursorMax {
		t.Fatalf("cursor is %d bytes", len(oversized))
	}
	_, err := e.s.ListAppActivity(c, e.user, e.tok, model.GetAppActivityListRequest{AppID: long, Cursor: oversized})
	wantCursorInvalid(t, err, "over 1024 bytes")

	// The last year the layout can write is valid on both engines.
	if res := e.list(t, c, app, with(func(c *activityCursor) { c.T = "9999-12-31 23:59:59" })); len(res.Items) != 1 {
		t.Fatalf("year 9999 = %+v", res.Items)
	}
}

func TestListAppActivity_FilterUnknownForeignMalformed(t *testing.T) {
	e := newListEnv(t, listNow)
	e.write(t, e.row(1, at(9, 0)))
	other, _ := e.newViewer(t)
	foreign := e.row(2, at(9, 5))
	foreign.UserID, foreign.ClientID = other, listClient2
	e.write(t, foreign)
	for _, appID := range []string{listClient2.String(), vo.NewId().String(), "abc"} {
		res := e.list(t, context.Background(), appID, "")
		if res.Items == nil || len(res.Items) != 0 || res.NextCursor != nil {
			t.Fatalf("appId %s: res = %+v", appID, res)
		}
		if len(res.Apps) != 1 || res.Apps[0].ID != listClient {
			t.Fatalf("appId %s: apps = %+v", appID, res.Apps)
		}
	}
	if res := e.list(t, context.Background(), listClient.String(), ""); len(res.Items) != 1 {
		t.Fatalf("own app = %+v", res.Items)
	}
}

func TestListAppActivity_FilterKeepsRemovedApps(t *testing.T) {
	e := newListEnv(t, listNow)
	gone := insertGlobalClient(t, e.s, listNow, "https://gone.example.test/cb")
	kept := e.row(1, at(9, 0))
	kept.ClientID = gone
	e.write(t, kept, e.row(2, at(9, 5)))
	if _, err := e.s.repo.DeleteClient(context.Background(), gone); err != nil {
		t.Fatal(err)
	}
	res := e.list(t, context.Background(), gone.String(), "")
	if len(res.Items) != 1 || res.Items[0].ClientID != gone.String() {
		t.Fatalf("items = %+v", res.Items)
	}
	if !slices.ContainsFunc(res.Apps, func(a model.AppActivityApp) bool { return a.ID == gone }) {
		t.Fatalf("apps = %+v", res.Apps)
	}
}

func TestListAppActivity_AppsSortedInGo(t *testing.T) {
	e := newListEnv(t, listNow)
	for i, name := range []string{"beta", "Alpha", "Ärger", "zeta"} {
		r := e.row(i+1, at(9, i))
		r.ClientID = vo.MustParseId(fmt.Sprintf("0190b0bb-0000-7000-8000-0000000000%02d", 10+i))
		r.AppName = name
		e.write(t, r)
	}
	res := e.list(t, context.Background(), "", "")
	var names []string
	for _, a := range res.Apps {
		names = append(names, a.Name)
	}
	if want := []string{"Alpha", "beta", "zeta", "Ärger"}; !slices.Equal(names, want) {
		t.Fatalf("apps = %v, want %v", names, want)
	}
}

func TestListAppActivity_GenericAndNamedRefusals(t *testing.T) {
	e := newListEnv(t, listNow)
	generic := e.row(1, at(9, 0))
	generic.Subject, generic.Verb, generic.Outcome = activity.SubjectRequest, activity.VerbDenied, activity.OutcomeRefused
	named := e.row(2, at(9, 5))
	named.Outcome, named.ResourceType, named.ResourceID = activity.OutcomeRefused, activity.SubjectTransaction, vo.NewId().String()
	e.write(t, generic, named)
	res := e.list(t, context.Background(), "", "")
	if len(res.Items) != 2 {
		t.Fatalf("items = %+v", res.Items)
	}
	n, g := res.Items[0], res.Items[1]
	if n.Subject != "transaction" || n.Verb != "added" || *n.Outcome != "refused" || n.Link != nil {
		t.Fatalf("named = %+v", n)
	}
	if g.Type != "write" || g.Subject != "request" || g.Verb != "denied" || *g.Outcome != "refused" || g.Link != nil {
		t.Fatalf("generic = %+v", g)
	}
}

func TestListAppActivity_MixedPagesUnicodeDSTLate(t *testing.T) {
	e := newListEnv(t, time.Date(2026, 3, 30, 12, 0, 0, 0, time.UTC))
	e.s.activityPageSize = 3
	const notes, calendar = "Заметки", "日历 ✓"
	utc := func(d, h, m int) time.Time { return time.Date(2026, 3, d, h, m, 0, 0, time.UTC) }
	mk := func(n int, when time.Time, kind activity.Kind, name string, subject activity.Subject, verb activity.Verb) model.AppActivityRow {
		r := e.row(n, when)
		r.Kind, r.AppName, r.Subject, r.Verb = kind, name, subject, verb
		if name == calendar {
			r.ClientID = listClient2
		}
		return r
	}
	W, R := activity.KindWrite, activity.KindRead
	tx, acct := activity.SubjectTransaction, activity.SubjectAccount
	e.write(t,
		mk(1, utc(28, 10, 0), W, notes, tx, activity.VerbAdded),
		mk(2, utc(28, 22, 30), R, notes, tx, activity.VerbRead),
		mk(3, utc(28, 23, 30), R, notes, tx, activity.VerbRead),
		mk(4, utc(29, 9, 0), W, calendar, acct, activity.VerbChanged),
		mk(5, utc(29, 21, 30), R, notes, tx, activity.VerbRead),
		mk(6, utc(29, 22, 30), R, calendar, acct, activity.VerbRead),
		mk(7, utc(30, 8, 0), W, notes, tx, activity.VerbDeleted),
		mk(8, utc(30, 9, 0), R, notes, tx, activity.VerbRead),
	)
	c := inZone(t, "Europe/Berlin")
	want := [][]string{
		{
			"reads|Заметки|transaction/read|2026-03-30|2026-03-30 11:00:00|1",
			"write|Заметки|transaction/deleted|2026-03-30|2026-03-30 10:00:00|1",
			"reads|日历 ✓|account/read|2026-03-30|2026-03-30 00:30:00|1",
		},
		{
			"reads|Заметки|transaction/read|2026-03-29|2026-03-29 23:30:00|2",
			"write|日历 ✓|account/changed|2026-03-29|2026-03-29 11:00:00|1",
			"reads|Заметки|transaction/read|2026-03-28|2026-03-28 23:30:00|1",
		},
		{
			"write|Заметки|transaction/added|2026-03-28|2026-03-28 11:00:00|1",
		},
	}
	if got := e.walk(t, c, describe); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("pages =\n%v\nwant\n%v", got, want)
	}

	first := e.list(t, c, "", "")
	e.write(t, mk(9, utc(29, 12, 0), W, notes, tx, activity.VerbAdded), mk(10, utc(29, 20, 0), R, notes, tx, activity.VerbRead))
	var rest [][]string
	for cursor := first.NextCursor; cursor != nil; {
		res := e.list(t, c, "", *cursor)
		var page []string
		for _, it := range res.Items {
			page = append(page, describe(it))
		}
		rest = append(rest, page)
		cursor = res.NextCursor
	}
	if fmt.Sprint(rest) != fmt.Sprint(want[1:]) {
		t.Fatalf("later pages changed:\n%v", rest)
	}

	fresh := flatten(e.walk(t, c, describe))
	wantFresh := append(append([]string{}, want[0]...),
		"reads|Заметки|transaction/read|2026-03-29|2026-03-29 23:30:00|3",
		"write|Заметки|transaction/added|2026-03-29|2026-03-29 14:00:00|1",
		"write|日历 ✓|account/changed|2026-03-29|2026-03-29 11:00:00|1",
		"reads|Заметки|transaction/read|2026-03-28|2026-03-28 23:30:00|1",
		"write|Заметки|transaction/added|2026-03-28|2026-03-28 11:00:00|1",
	)
	if !slices.Equal(fresh, wantFresh) {
		t.Fatalf("fresh walk =\n%v\nwant\n%v", fresh, wantFresh)
	}
}

func TestListAppActivity_IsolationOnSharedAccount(t *testing.T) {
	e := newListEnv(t, listNow)
	shared := vo.NewId()
	guest, guestTok := e.newViewer(t)
	e.vis.ids[e.user] = []vo.Id{shared}
	e.vis.ids[guest] = []vo.Id{shared}
	r := e.row(1, at(9, 0))
	r.Subject, r.Verb, r.ResourceType, r.ResourceID = activity.SubjectAccount, activity.VerbChanged, activity.SubjectAccount, shared.String()
	ownRead := e.read(2, at(9, 5))
	// The guest's rows are newer, so the guest's watermark covers the owner's
	// ids too: only the user filter keeps them apart, in both branches.
	guestWrite, guestRead := e.row(3, at(9, 10)), e.read(4, at(9, 15))
	guestWrite.UserID, guestRead.UserID = guest, guest
	guestWrite.AppName, guestRead.AppName = "guest-write", "guest-read"
	e.write(t, r, ownRead, guestWrite, guestRead)

	res, err := e.s.ListAppActivity(context.Background(), guest, guestTok, model.GetAppActivityListRequest{})
	if err != nil || res.NextCursor != nil {
		t.Fatalf("guest = %+v, %v", res, err)
	}
	var got []string
	for _, it := range res.Items {
		got = append(got, describe(it))
	}
	if want := []string{
		"reads|guest-read|transaction/read|2026-12-07|2026-12-07 09:15:00|1",
		"write|guest-write|transaction/added|2026-12-07|2026-12-07 09:10:00|1",
	}; !slices.Equal(got, want) {
		t.Fatalf("guest items = %v, want %v", got, want)
	}
	own := e.list(t, context.Background(), "", "")
	if len(own.Items) != 2 || own.Items[0].AppName != "Notes" || own.Items[0].Count != 1 || own.Items[1].Link == nil ||
		*own.Items[1].Link != (model.AppActivityLink{Type: "account", ID: shared.String()}) {
		t.Fatalf("owner = %+v", own.Items)
	}
}

func TestListAppActivity_LinksOnlyVisibleAccounts(t *testing.T) {
	e := newListEnv(t, listNow)
	visible, gone := vo.NewId(), vo.NewId()
	e.vis.ids[e.user] = []vo.Id{visible}
	mk := func(n int, typ activity.Subject, id vo.Id) model.AppActivityRow {
		r := e.row(n, at(9, n))
		r.Subject, r.Verb, r.ResourceType, r.ResourceID = activity.SubjectAccount, activity.VerbChanged, typ, id.String()
		return r
	}
	e.write(t, mk(1, activity.SubjectAccount, visible), mk(2, activity.SubjectAccount, gone), mk(3, activity.SubjectTransaction, visible))
	res := e.list(t, context.Background(), "", "")
	links := map[string]*model.AppActivityLink{}
	for _, it := range res.Items {
		links[it.AppName] = it.Link
	}
	if l := links["r1"]; l == nil || *l != (model.AppActivityLink{Type: "account", ID: visible.String()}) {
		t.Fatalf("visible account link = %+v", l)
	}
	if links["r2"] != nil || links["r3"] != nil {
		t.Fatalf("links = %+v", links)
	}
	if e.vis.calls != 1 {
		t.Fatalf("visibility asked %d times, want once per page", e.vis.calls)
	}
}

func TestListAppActivity_FoldedRowsJoinTheDaySummary(t *testing.T) {
	e := newListEnv(t, listNow)
	folded := e.read(1, at(9, 0))
	folded.Subject, folded.Verb, folded.Outcome, folded.Count = activity.SubjectRequest, activity.VerbDenied, activity.OutcomeRefused, 40
	folded.FoldKey = listGrant.String() + "@2026-12-07 09:00"
	single := e.read(2, at(9, 20))
	single.Subject, single.Verb, single.Outcome = activity.SubjectRequest, activity.VerbDenied, activity.OutcomeRefused
	e.write(t, folded, single)
	res := e.list(t, context.Background(), "", "")
	if len(res.Items) != 1 {
		t.Fatalf("items = %+v", res.Items)
	}
	s := res.Items[0]
	if s.Type != "reads" || s.Subject != "request" || s.Verb != "denied" || s.Count != 41 || *s.Counts != (model.AppActivityCounts{Refused: 41}) {
		t.Fatalf("summary = %+v", s)
	}
}

func TestListAppActivity_DeletedUser(t *testing.T) {
	e := newListEnv(t, listNow)
	other, otherTok := e.newViewer(t)
	theirs := e.row(2, at(9, 5))
	theirs.UserID = other
	e.write(t, e.row(1, at(9, 0)), theirs)
	if _, err := e.db.Raw.ExecContext(context.Background(), e.db.Rebind("DELETE FROM users WHERE id = ?"), e.user.String()); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := e.db.Raw.QueryRowContext(context.Background(), e.db.Rebind("SELECT COUNT(*) FROM app_activity WHERE user_id = ?"), e.user.String()).Scan(&n); err != nil || n != 0 {
		t.Fatalf("rows left = %d, %v", n, err)
	}
	res, err := e.s.ListAppActivity(context.Background(), other, otherTok, model.GetAppActivityListRequest{})
	if err != nil || len(res.Items) != 1 || res.Items[0].AppName != "r2" {
		t.Fatalf("other user = %+v, %v", res, err)
	}
}

func TestListAppActivity_PersonalTokenSource(t *testing.T) {
	e := newListEnv(t, listNow)
	token := vo.MustParseId("0190b0bb-0000-7000-8000-00000000f001")
	app := e.row(1, at(8, 0))
	write, read := e.row(2, at(9, 0)), e.read(3, at(10, 0))
	for _, r := range []*model.AppActivityRow{&write, &read} {
		r.ClientID, r.GrantID, r.AppName, r.Source = token, token, "Script", activity.SourceToken
	}
	e.write(t, app, write, read)

	res := e.list(t, context.Background(), "", "")
	if len(res.Items) != 3 || res.Items[0].Source != "token" || res.Items[1].Source != "token" || res.Items[2].Source != "app" {
		t.Fatalf("items = %+v", res.Items)
	}
	wantApps := []model.AppActivityApp{{ID: token, Name: "Script", Source: activity.SourceToken}, {ID: listClient, Name: "r1", Source: activity.SourceApp}}
	if !slices.Equal(res.Apps, wantApps) {
		t.Fatalf("apps = %+v, want %+v", res.Apps, wantApps)
	}
	res = e.list(t, context.Background(), token.String(), "")
	if len(res.Items) != 2 || res.Items[0].ClientID != token.String() || res.Items[1].ClientID != token.String() {
		t.Fatalf("filtered by the token: %+v", res.Items)
	}
}
