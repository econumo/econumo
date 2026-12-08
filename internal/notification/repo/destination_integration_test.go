package repo_test

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

func (e env) destination(userID vo.Id, provider, address, instance string) model.Destination {
	return model.Destination{
		ID: vo.NewId(), UserID: userID, Provider: provider, Address: address,
		SenderInstanceID: instance, DisplayName: "name", ConnectedAt: t0,
	}
}

// pendingFor stores an active warning of the user with a pending delivery to
// the destination.
func (e env) pendingFor(t *testing.T, d model.Destination) vo.Id {
	t.Helper()
	n := e.notification(model.NotificationActive, model.PaymentKindTransaction, vo.NewId(), "")
	n.UserID = d.UserID
	mustNoErr(t, e.repo.InsertLowBalance(context.Background(), n))
	mustNoErr(t, e.repo.InsertDelivery(context.Background(), model.Delivery{
		NotificationID: n.ID, DestinationID: d.ID, Provider: d.Provider, Status: model.DeliveryPending, NextAttemptAt: t0,
	}))
	return n.ID
}

func TestDestinations_ConnectDisplacesAndSkips(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	userB := vo.MustParseId(e.f.User(fixture.User{Email: "second@example.test"}))

	// A holds chat 7 under bot 1, B holds chat 8 under bot 2.
	aChat7 := e.destination(e.userID, model.ProviderTelegram, "7", "1")
	mustNoErr(t, e.dest.ConnectDestination(ctx, aChat7, nil))
	bChat8 := e.destination(userB, model.ProviderTelegram, "8", "2")
	mustNoErr(t, e.dest.ConnectDestination(ctx, bChat8, nil))
	aWarning, bWarning := e.pendingFor(t, aChat7), e.pendingFor(t, bChat8)

	// A confirms chat 8 under bot 3: her chat 7 (displaced) and B's chat 8
	// (same address, another bot) both go, their pending deliveries skipped.
	aChat8 := e.destination(e.userID, model.ProviderTelegram, "8", "3")
	mustNoErr(t, e.dest.ConnectDestination(ctx, aChat8, []vo.Id{aChat7.ID}))

	for _, id := range []vo.Id{aChat7.ID, bChat8.ID} {
		if got, err := e.dest.Destination(ctx, id); err != nil || got != nil {
			t.Fatalf("displaced destination %s kept: %+v %v", id, got, err)
		}
	}
	got, err := e.dest.DestinationByAddress(ctx, model.ProviderTelegram, "3", "8")
	mustNoErr(t, err)
	if got == nil || got.ID != aChat8.ID || got.UserID != e.userID || got.DisplayName != "name" || !got.ConnectedAt.Equal(t0) {
		t.Fatalf("chat 8 = %+v", got)
	}
	if other, _ := e.dest.DestinationByAddress(ctx, model.ProviderTelegram, "2", "8"); other != nil {
		t.Fatalf("lookup ignores the sender instance: %+v", other)
	}
	for _, nid := range []vo.Id{aWarning, bWarning} {
		if status, _, found := e.deliveryState(t, nid); !found || status != string(model.DeliverySkipped) {
			t.Fatalf("delivery of a displaced destination: %q found=%v, want skipped and kept", status, found)
		}
	}
}

func TestDestinations_ConnectRollsBackOnConflict(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	first := e.destination(e.userID, model.ProviderTelegram, "7", "1")
	mustNoErr(t, e.dest.ConnectDestination(ctx, first, nil))
	warning := e.pendingFor(t, first)

	// The insert fails after the displacement ran.
	invalid := e.destination(e.userID, model.ProviderTelegram, "", "1")
	if err := e.dest.ConnectDestination(ctx, invalid, []vo.Id{first.ID}); err == nil {
		t.Fatal("invalid destination connected")
	}
	if got, _ := e.dest.Destination(ctx, first.ID); got == nil || got.Address != "7" {
		t.Fatalf("failed connect removed the destination: %+v", got)
	}
	if status, _, _ := e.deliveryState(t, warning); status != string(model.DeliveryPending) {
		t.Fatalf("failed connect skipped a delivery: %q", status)
	}
}

// The schema leaves "one per user" to the provider's policy: a multi-device
// provider keeps several destinations of one user.
func TestDestinations_SeveralPerUser(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	laptop := e.destination(e.userID, "testpush", "https://push.example.test/a", "")
	phone := e.destination(e.userID, "testpush", "https://push.example.test/b", "")
	mustNoErr(t, e.dest.ConnectDestination(ctx, laptop, nil))
	mustNoErr(t, e.dest.ConnectDestination(ctx, phone, nil))
	got, err := e.dest.Destinations(ctx, e.userID, "testpush")
	mustNoErr(t, err)
	if len(got) != 2 {
		t.Fatalf("destinations = %+v", got)
	}
	if tg, _ := e.dest.Destinations(ctx, e.userID, model.ProviderTelegram); len(tg) != 0 {
		t.Fatalf("another provider's destinations listed: %+v", tg)
	}
	mustNoErr(t, e.dest.RemoveDestination(ctx, laptop.ID))
	if got, _ := e.dest.Destinations(ctx, e.userID, "testpush"); len(got) != 1 || got[0].ID != phone.ID {
		t.Fatalf("after remove: %+v", got)
	}
}

func TestDestinations_DataIsAJSONObject(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	d := e.destination(e.userID, model.ProviderTelegram, "7", "1")
	mustNoErr(t, e.dest.ConnectDestination(ctx, d, nil))
	var data string
	mustNoErr(t, e.db.Raw.QueryRowContext(ctx, e.db.Rebind("SELECT data FROM notification_destinations WHERE id = ?"), d.ID.String()).Scan(&data))
	if data != "{}" {
		t.Fatalf("data = %q", data)
	}
	for _, bad := range []string{"null", "[]", `{"x":1}`, "{} {}"} {
		if _, err := e.db.Raw.ExecContext(ctx, e.db.Rebind("UPDATE notification_destinations SET data = ? WHERE id = ?"), bad, d.ID.String()); err != nil {
			t.Fatal(err)
		}
		if _, err := e.dest.Destination(ctx, d.ID); err == nil {
			t.Fatalf("data %q read without error", bad)
		}
	}
}

func TestVerifications_TokenConsumedOnce(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	mustNoErr(t, e.dest.PutVerification(ctx, model.Verification{
		ID: vo.NewId(), UserID: e.userID, Provider: model.ProviderTelegram, Stage: model.VerificationToken,
		SecretHash: "hash-1", Generation: 4, ExpiresAt: t0.Add(10 * time.Minute),
	}))

	if _, _, ok, err := e.dest.ConsumeToken(ctx, "testpush", "hash-1", t0); err != nil || ok {
		t.Fatalf("another provider consumed the token: ok=%v err=%v", ok, err)
	}
	if _, _, ok, err := e.dest.ConsumeToken(ctx, model.ProviderTelegram, "hash-1", t0.Add(11*time.Minute)); err != nil || ok {
		t.Fatalf("expired token consumed: ok=%v err=%v", ok, err)
	}
	userID, gen, ok, err := e.dest.ConsumeToken(ctx, model.ProviderTelegram, "hash-1", t0.Add(time.Minute))
	mustNoErr(t, err)
	if !ok || userID != e.userID || gen != 4 {
		t.Fatalf("consume: ok=%v user=%v gen=%d", ok, userID, gen)
	}
	if _, _, ok, err := e.dest.ConsumeToken(ctx, model.ProviderTelegram, "hash-1", t0.Add(time.Minute)); err != nil || ok {
		t.Fatalf("second consume: ok=%v err=%v", ok, err)
	}
}

// A challenge's hash is never accepted as a deep-link token.
func TestVerifications_ChallengeIsNotAToken(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	mustNoErr(t, e.dest.PutVerification(ctx, model.Verification{
		ID: vo.NewId(), UserID: e.userID, Provider: model.ProviderTelegram, Stage: model.VerificationChallenge,
		SecretHash: "hash-c", Address: "7", SenderInstanceID: "1", ExpiresAt: t0.Add(10 * time.Minute),
	}))
	if _, _, ok, err := e.dest.ConsumeToken(ctx, model.ProviderTelegram, "hash-c", t0); err != nil || ok {
		t.Fatalf("challenge consumed as a token: ok=%v err=%v", ok, err)
	}
}

func TestVerifications_StagesReplacedSeparately(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	challenge := model.Verification{
		ID: vo.NewId(), UserID: e.userID, Provider: model.ProviderTelegram, Stage: model.VerificationChallenge,
		SecretHash: "c1", Address: "7", SenderInstanceID: "1", DisplayName: "a", Generation: 2, ExpiresAt: t0.Add(10 * time.Minute),
	}
	mustNoErr(t, e.dest.PutVerification(ctx, challenge))
	for _, h := range []string{"t1", "t2"} {
		mustNoErr(t, e.dest.PutVerification(ctx, model.Verification{
			ID: vo.NewId(), UserID: e.userID, Provider: model.ProviderTelegram, Stage: model.VerificationToken,
			SecretHash: h, ExpiresAt: t0.Add(10 * time.Minute),
		}))
	}
	if _, _, ok, _ := e.dest.ConsumeToken(ctx, model.ProviderTelegram, "t1", t0); ok {
		t.Fatal("a replaced token still works")
	}
	got, err := e.dest.Verification(ctx, e.userID, model.ProviderTelegram, model.VerificationChallenge)
	mustNoErr(t, err)
	if got == nil || got.ID != challenge.ID || got.Address != "7" || got.SenderInstanceID != "1" || got.Generation != 2 {
		t.Fatalf("a new token replaced the challenge: %+v", got)
	}

	n, err := e.dest.BumpChallengeAttempts(ctx, *got)
	mustNoErr(t, err)
	if n != 1 {
		t.Fatalf("attempts %d, want 1", n)
	}
	replaced := challenge
	replaced.ID, replaced.SecretHash = vo.NewId(), "c2"
	mustNoErr(t, e.dest.PutVerification(ctx, replaced))
	if _, err := e.dest.BumpChallengeAttempts(ctx, challenge); err == nil {
		t.Fatal("bumped a replaced challenge")
	}
	// Deleting by a stale id leaves the newer challenge.
	mustNoErr(t, e.dest.DeleteVerification(ctx, challenge))
	if got, _ := e.dest.Verification(ctx, e.userID, model.ProviderTelegram, model.VerificationChallenge); got == nil || got.ID != replaced.ID || got.Attempts != 0 {
		t.Fatalf("challenge after a stale delete: %+v", got)
	}
}

func TestVerifications_DeleteChallengesForAddress(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	userB := vo.MustParseId(e.f.User(fixture.User{Email: "second@example.test"}))
	userC := vo.MustParseId(e.f.User(fixture.User{Email: "third@example.test"}))
	put := func(user vo.Id, hash, address, instance string) {
		mustNoErr(t, e.dest.PutVerification(ctx, model.Verification{
			ID: vo.NewId(), UserID: user, Provider: model.ProviderTelegram, Stage: model.VerificationChallenge,
			SecretHash: hash, Address: address, SenderInstanceID: instance, ExpiresAt: t0.Add(10 * time.Minute),
		}))
	}
	put(e.userID, "a", "7", "1")
	put(userB, "b", "7", "1")
	put(userC, "c", "7", "2")

	mustNoErr(t, e.dest.DeleteChallengesForAddress(ctx, model.ProviderTelegram, "1", "7"))
	for _, u := range []vo.Id{e.userID, userB} {
		if got, _ := e.dest.Verification(ctx, u, model.ProviderTelegram, model.VerificationChallenge); got != nil {
			t.Fatalf("challenge for the chat survived: %+v", got)
		}
	}
	if got, _ := e.dest.Verification(ctx, userC, model.ProviderTelegram, model.VerificationChallenge); got == nil {
		t.Fatal("another bot's challenge was deleted")
	}
}

func TestVerifications_SchemaRefusesBadRows(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.dest.PutVerification(ctx, model.Verification{
		ID: vo.NewId(), UserID: e.userID, Provider: model.ProviderTelegram, Stage: "other",
		SecretHash: "x", ExpiresAt: t0,
	}); err == nil {
		t.Fatal("unknown stage stored")
	}
	if err := e.dest.PutVerification(ctx, model.Verification{
		ID: vo.NewId(), UserID: e.userID, Provider: model.ProviderTelegram, Stage: model.VerificationChallenge,
		SecretHash: "y", ExpiresAt: t0,
	}); err == nil {
		t.Fatal("challenge without an address stored")
	}
	if err := e.dest.ConnectDestination(ctx, e.destination(e.userID, model.ProviderTelegram, "", "1"), nil); err == nil {
		t.Fatal("destination without an address stored")
	}
}

func TestCursors_PerSenderInstance(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if off, at, err := e.dest.Cursor(ctx, model.ProviderTelegram, "1"); err != nil || off != 0 || !at.IsZero() {
		t.Fatalf("empty cursor: %d %v %v", off, at, err)
	}
	mustNoErr(t, e.dest.SetCursor(ctx, model.ProviderTelegram, "1", 42, t0))
	mustNoErr(t, e.dest.SetCursor(ctx, model.ProviderTelegram, "1", 43, t0.Add(time.Minute)))
	mustNoErr(t, e.dest.SetCursor(ctx, model.ProviderTelegram, "2", 7, t0))
	off, at, err := e.dest.Cursor(ctx, model.ProviderTelegram, "1")
	mustNoErr(t, err)
	if off != 43 || !at.Equal(t0.Add(time.Minute)) {
		t.Fatalf("cursor 1: %d %v", off, at)
	}
	mustNoErr(t, e.dest.ClearCursor(ctx, model.ProviderTelegram, "1"))
	if off, _, _ := e.dest.Cursor(ctx, model.ProviderTelegram, "1"); off != 0 {
		t.Fatalf("cursor after clear: %d", off)
	}
	if off, _, _ := e.dest.Cursor(ctx, model.ProviderTelegram, "2"); off != 7 {
		t.Fatalf("clearing one bot's cursor touched another: %d", off)
	}
}

func TestDestinations_RevokeUser(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	userB := vo.MustParseId(e.f.User(fixture.User{Email: "second@example.test"}))
	tg := e.destination(e.userID, model.ProviderTelegram, "7", "1")
	push := e.destination(e.userID, "testpush", "https://push.example.test/a", "")
	other := e.destination(userB, model.ProviderTelegram, "8", "1")
	for _, d := range []model.Destination{tg, push, other} {
		mustNoErr(t, e.dest.ConnectDestination(ctx, d, nil))
	}
	tgWarning, pushWarning, otherWarning := e.pendingFor(t, tg), e.pendingFor(t, push), e.pendingFor(t, other)
	mustNoErr(t, e.dest.PutVerification(ctx, model.Verification{ID: vo.NewId(), UserID: e.userID, Provider: model.ProviderTelegram,
		Stage: model.VerificationToken, SecretHash: "t", ExpiresAt: t0.Add(10 * time.Minute)}))
	mustNoErr(t, e.dest.PutVerification(ctx, model.Verification{ID: vo.NewId(), UserID: e.userID, Provider: model.ProviderTelegram,
		Stage: model.VerificationChallenge, SecretHash: "c", Address: "9", SenderInstanceID: "1", ExpiresAt: t0.Add(10 * time.Minute)}))

	mustNoErr(t, e.dest.RevokeUser(ctx, e.userID))

	for _, d := range []model.Destination{tg, push} {
		if got, _ := e.dest.Destination(ctx, d.ID); got != nil {
			t.Fatalf("destination survived: %+v", got)
		}
	}
	if got, _ := e.dest.Destination(ctx, other.ID); got == nil {
		t.Fatal("another user's destination was revoked")
	}
	if _, _, ok, _ := e.dest.ConsumeToken(ctx, model.ProviderTelegram, "t", t0); ok {
		t.Fatal("token survived")
	}
	if got, _ := e.dest.Verification(ctx, e.userID, model.ProviderTelegram, model.VerificationChallenge); got != nil {
		t.Fatal("challenge survived")
	}
	for nid, want := range map[vo.Id]model.DeliveryStatus{tgWarning: model.DeliverySkipped, pushWarning: model.DeliverySkipped, otherWarning: model.DeliveryPending} {
		if status, _, _ := e.deliveryState(t, nid); status != string(want) {
			t.Fatalf("delivery %s: %q, want %q", nid, status, want)
		}
	}
}

func TestPurge_DropsExpiredVerifications(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	mustNoErr(t, e.dest.PutVerification(ctx, model.Verification{ID: vo.NewId(), UserID: e.userID, Provider: model.ProviderTelegram,
		Stage: model.VerificationChallenge, SecretHash: "c", Address: "9", SenderInstanceID: "1", ExpiresAt: t0}))
	mustNoErr(t, e.repo.Purge(ctx, t0))
	if got, _ := e.dest.Verification(ctx, e.userID, model.ProviderTelegram, model.VerificationChallenge); got != nil {
		t.Fatalf("expired challenge kept: %+v", got)
	}
}

func (e env) corruptPushRow(t *testing.T) model.Destination {
	t.Helper()
	d := e.destination(e.userID, model.ProviderWebPush, "https://push.example/bad", "")
	mustNoErr(t, e.dest.ConnectDestination(context.Background(), d, nil))
	if _, err := e.db.Raw.ExecContext(context.Background(), e.db.Rebind("UPDATE notification_destinations SET data = ? WHERE id = ?"), "not json", d.ID.String()); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestDestinationRefs_NoDecode(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	bad := e.corruptPushRow(t)
	tg := e.destination(e.userID, model.ProviderTelegram, "7", "1")
	mustNoErr(t, e.dest.ConnectDestination(ctx, tg, nil))
	other := e.destination(e.userID, "testpush", "x", "")
	mustNoErr(t, e.dest.ConnectDestination(ctx, other, nil))

	refs, err := e.dest.DestinationRefs(ctx, e.userID, []string{model.ProviderWebPush, model.ProviderTelegram})
	mustNoErr(t, err)
	got := map[vo.Id]string{}
	for _, r := range refs {
		got[r.ID] = r.Provider
	}
	if len(refs) != 2 || got[bad.ID] != model.ProviderWebPush || got[tg.ID] != model.ProviderTelegram {
		t.Fatalf("refs = %+v", refs)
	}
	if refs, err := e.dest.DestinationRefs(ctx, e.userID, nil); err != nil || len(refs) != 0 {
		t.Fatalf("no providers: refs = %+v, err = %v", refs, err)
	}
}

func TestDestinations_CorruptPushRowListed(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	bad := e.corruptPushRow(t)
	healthy := e.destination(e.userID, model.ProviderWebPush, "https://push.example/ok", "")
	healthy.ConnectedAt = t0.Add(time.Minute)
	mustNoErr(t, e.dest.ConnectDestination(ctx, healthy, nil))

	got, err := e.dest.Destinations(ctx, e.userID, model.ProviderWebPush)
	mustNoErr(t, err)
	if len(got) != 2 || got[0].ID != bad.ID || !got[0].Corrupt || got[0].Data != (model.DestinationData{}) ||
		got[1].ID != healthy.ID || got[1].Corrupt {
		t.Fatalf("destinations = %+v", got)
	}
	one, err := e.dest.Destination(ctx, bad.ID)
	mustNoErr(t, err)
	if one == nil || !one.Corrupt {
		t.Fatalf("destination = %+v", one)
	}
}

func (e env) pushDevice(t *testing.T, data model.DestinationData) model.Destination {
	t.Helper()
	d := e.destination(e.userID, model.ProviderWebPush, "https://push.example/"+vo.NewId().String(), "v1:x")
	d.Data = data
	mustNoErr(t, e.dest.ConnectDestination(context.Background(), d, nil))
	return d
}

func (e env) setRawData(t *testing.T, id vo.Id, data string) {
	t.Helper()
	if _, err := e.db.Raw.ExecContext(context.Background(), e.db.Rebind("UPDATE notification_destinations SET data = ? WHERE id = ?"), data, id.String()); err != nil {
		t.Fatal(err)
	}
}

// A write that lands between the read and the update is not lost: the update
// is tried again against the new value.
func TestUpdateDestinationData_CAS(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	d := e.pushDevice(t, model.DestinationData{P256dh: "p", Auth: "a", SessionID: "s", Failures: 1})
	var seen []model.DestinationData
	updated, err := e.dest.UpdateDestinationData(ctx, d.ID, func(cur model.DestinationData, corrupt bool) (model.DestinationData, *string, bool) {
		if corrupt {
			t.Fatal("healthy row read as corrupt")
		}
		seen = append(seen, cur)
		if len(seen) == 1 {
			e.setRawData(t, d.ID, `{"p256dh":"p","auth":"a","sessionId":"s","failures":1,"expired":true}`)
		}
		cur.Failures++
		return cur, nil, true
	})
	mustNoErr(t, err)
	if !updated || len(seen) != 2 || !seen[1].Expired {
		t.Fatalf("updated=%v seen=%+v, want a second try against the expired row", updated, seen)
	}
	got, err := e.dest.Destination(ctx, d.ID)
	mustNoErr(t, err)
	want := model.DestinationData{P256dh: "p", Auth: "a", SessionID: "s", Failures: 2, Expired: true}
	if got == nil || got.Data != want || got.DisplayName != "name" {
		t.Fatalf("destination = %+v, want data %+v and the label kept", got, want)
	}
}

func TestUpdateDestinationData_GivesUpAfterThreeTries(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	d := e.pushDevice(t, model.DestinationData{SessionID: "s"})
	calls := 0
	updated, err := e.dest.UpdateDestinationData(ctx, d.ID, func(cur model.DestinationData, _ bool) (model.DestinationData, *string, bool) {
		calls++
		e.setRawData(t, d.ID, `{"sessionId":"s","failures":`+strconv.Itoa(calls)+`}`)
		cur.Expired = true
		return cur, nil, true
	})
	if err == nil || updated || calls != 3 {
		t.Fatalf("updated=%v err=%v calls=%d, want an error after 3 tries", updated, err, calls)
	}
	got, _ := e.dest.Destination(ctx, d.ID)
	if got == nil || got.Data != (model.DestinationData{SessionID: "s", Failures: 3}) {
		t.Fatalf("destination = %+v, want the other writer's value", got)
	}
}

func TestUpdateDestinationData_NoWriteAndMissing(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	bad := e.corruptPushRow(t)
	updated, err := e.dest.UpdateDestinationData(ctx, bad.ID, func(cur model.DestinationData, corrupt bool) (model.DestinationData, *string, bool) {
		if !corrupt || cur != (model.DestinationData{}) {
			t.Fatalf("corrupt=%v data=%+v, want a corrupt zero read", corrupt, cur)
		}
		return model.DestinationData{Expired: true}, nil, false
	})
	if err != nil || updated {
		t.Fatalf("write=false: updated=%v err=%v", updated, err)
	}
	var raw string
	mustNoErr(t, e.db.Raw.QueryRowContext(ctx, e.db.Rebind("SELECT data FROM notification_destinations WHERE id = ?"), bad.ID.String()).Scan(&raw))
	if raw != "not json" {
		t.Fatalf("data = %q, want untouched", raw)
	}

	called := false
	updated, err = e.dest.UpdateDestinationData(ctx, vo.NewId(), func(cur model.DestinationData, _ bool) (model.DestinationData, *string, bool) {
		called = true
		return cur, nil, true
	})
	if err != nil || updated || called {
		t.Fatalf("missing row: updated=%v err=%v called=%v", updated, err, called)
	}
}

// A label is written together with the data, in the same compare-and-set.
func TestUpdateDestinationData_Label(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	d := e.pushDevice(t, model.DestinationData{P256dh: "p", Auth: "a", SessionID: "s", Failures: 2})
	label := "iPhone"
	updated, err := e.dest.UpdateDestinationData(ctx, d.ID, func(cur model.DestinationData, _ bool) (model.DestinationData, *string, bool) {
		cur.Failures = 0
		return cur, &label, true
	})
	mustNoErr(t, err)
	got, _ := e.dest.Destination(ctx, d.ID)
	if !updated || got == nil || got.DisplayName != "iPhone" || got.Data.Failures != 0 || got.Data.SessionID != "s" {
		t.Fatalf("updated=%v destination=%+v", updated, got)
	}

	// A label changed by another writer between the read and a data-only
	// update survives it.
	calls := 0
	_, err = e.dest.UpdateDestinationData(ctx, d.ID, func(cur model.DestinationData, _ bool) (model.DestinationData, *string, bool) {
		calls++
		if calls == 1 {
			if _, err := e.db.Raw.ExecContext(ctx, e.db.Rebind("UPDATE notification_destinations SET display_name = ? WHERE id = ?"), "Mac", d.ID.String()); err != nil {
				t.Fatal(err)
			}
		}
		cur.Expired = true
		return cur, nil, true
	})
	mustNoErr(t, err)
	got, _ = e.dest.Destination(ctx, d.ID)
	if got == nil || got.DisplayName != "Mac" || !got.Data.Expired || calls != 2 {
		t.Fatalf("destination = %+v, calls = %d", got, calls)
	}
}

func (e env) rawData(t *testing.T, id vo.Id) string {
	t.Helper()
	var raw string
	mustNoErr(t, e.db.Raw.QueryRowContext(context.Background(), e.db.Rebind("SELECT data FROM notification_destinations WHERE id = ?"), id.String()).Scan(&raw))
	return raw
}

// A delete against data that changed since it was read removes nothing and
// leaves the pending deliveries pending, on its own and nested in a caller's
// transaction that commits.
func TestDeleteDestinationIfData_StaleData(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	d := e.pushDevice(t, model.DestinationData{P256dh: "p", Auth: "a", SessionID: "s", Failures: 3})
	warning := e.pendingFor(t, d)
	stale := e.rawData(t, d.ID)
	e.setRawData(t, d.ID, `{"p256dh":"p","auth":"a","sessionId":"s"}`)

	check := func(name string) {
		t.Helper()
		if got, err := e.dest.Destination(ctx, d.ID); err != nil || got == nil {
			t.Fatalf("%s: destination gone: %v", name, err)
		}
		if status, _, found := e.deliveryState(t, warning); !found || status != string(model.DeliveryPending) {
			t.Fatalf("%s: delivery %q found=%v, want pending", name, status, found)
		}
	}
	deleted, err := e.dest.DeleteDestinationIfData(ctx, d.ID, stale)
	if err != nil || deleted {
		t.Fatalf("deleted=%v err=%v, want nothing deleted", deleted, err)
	}
	check("alone")
	mustNoErr(t, e.db.TX.WithTx(ctx, func(ctx context.Context) error {
		deleted, err := e.dest.DeleteDestinationIfData(ctx, d.ID, stale)
		if err != nil || deleted {
			t.Fatalf("nested: deleted=%v err=%v, want nothing deleted", deleted, err)
		}
		return nil
	}))
	check("nested")

	deleted, err = e.dest.DeleteDestinationIfData(ctx, d.ID, e.rawData(t, d.ID))
	if err != nil || !deleted {
		t.Fatalf("current data: deleted=%v err=%v", deleted, err)
	}
	if got, err := e.dest.Destination(ctx, d.ID); err != nil || got != nil {
		t.Fatalf("destination kept: %+v %v", got, err)
	}
	if status, _, found := e.deliveryState(t, warning); !found || status != string(model.DeliverySkipped) {
		t.Fatalf("delivery %q found=%v, want skipped", status, found)
	}
}

func TestListDestinationsByProvider_EveryUserRawAndCorrupt(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	other := vo.MustParseId(e.f.User(fixture.User{Email: "other@example.test"}))
	mine := e.pushDevice(t, model.DestinationData{P256dh: "p", Auth: "a", SessionID: "s"})
	theirs := e.destination(other, model.ProviderWebPush, "https://push.example/theirs", "v1:x")
	mustNoErr(t, e.dest.ConnectDestination(ctx, theirs, nil))
	bad := e.corruptPushRow(t)
	mustNoErr(t, e.dest.ConnectDestination(ctx, e.destination(e.userID, model.ProviderTelegram, "7", "1"), nil))

	rows, err := e.dest.ListDestinationsByProvider(ctx, model.ProviderWebPush)
	mustNoErr(t, err)
	got := map[vo.Id]notification.StoredDestination{}
	for _, r := range rows {
		got[r.ID] = r
	}
	if len(rows) != 3 || got[mine.ID].RawData != e.rawData(t, mine.ID) || got[mine.ID].Data.SessionID != "s" ||
		!got[theirs.ID].UserID.Equal(other) || !got[bad.ID].Corrupt || got[bad.ID].RawData != "not json" {
		t.Fatalf("rows = %+v", rows)
	}
	one, err := e.dest.StoredDestination(ctx, bad.ID)
	mustNoErr(t, err)
	if one == nil || !one.Corrupt || one.RawData != "not json" {
		t.Fatalf("stored destination = %+v", one)
	}
	if one, err := e.dest.StoredDestination(ctx, vo.NewId()); err != nil || one != nil {
		t.Fatalf("missing: %+v %v", one, err)
	}
}
