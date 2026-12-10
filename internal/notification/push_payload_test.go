package notification

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/shared/vo"
)

func pushFacts() MessageFacts {
	return MessageFacts{
		Account: "Checking", Name: "Electricity",
		Amount: vo.NewDecimal("120"), Needed: vo.NewDecimal("40"), CurrencyCode: "EUR", FractionDigits: 2,
		Date:  time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC),
		Today: time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC),
	}
}

func decodePayload(t *testing.T, b []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("payload %q: %v", b, err)
	}
	return m
}

func TestRenderPush(t *testing.T) {
	id, account := vo.NewId(), vo.NewId()
	expires := time.Date(2026, 12, 10, 22, 0, 0, 0, time.UTC)
	c := RenderPush("en", pushFacts(), id, account, expires)
	if c.Tag != id.String() || c.Title != "Low balance" || c.URL != "/account/"+account.String() || c.Expires != expires.Unix() {
		t.Fatalf("content = %+v", c)
	}
	for _, want := range []string{"Checking", "Electricity", "120.00 EUR", "40.00 EUR", "Dec 12"} {
		if !strings.Contains(c.Body, want) {
			t.Errorf("body %q lacks %q", c.Body, want)
		}
	}
	if strings.Contains(c.Body, "inbox") {
		t.Errorf("body links the Inbox: %q", c.Body)
	}

	ru := RenderPush("ru", pushFacts(), id, account, expires)
	if ru.Title == "" || ru.Title == c.Title || ru.Title == "notifications.push.title" || !strings.Contains(ru.Body, "12 декабря") {
		t.Fatalf("ru content = %+v", ru)
	}
}

func TestEncodePush(t *testing.T) {
	c := PushContent{Tag: "t1", Title: "Low balance", Body: "Checking needs 40.00 EUR", URL: "/account/a1", Expires: 1765555200}
	b, err := encodePush(c)
	if err != nil {
		t.Fatal(err)
	}
	m := decodePayload(t, b)
	want := map[string]any{"v": float64(1), "tag": "t1", "title": "Low balance", "body": "Checking needs 40.00 EUR", "url": "/account/a1", "expires": float64(1765555200)}
	if len(m) != len(want) {
		t.Fatalf("payload = %v", m)
	}
	for k, v := range want {
		if m[k] != v {
			t.Fatalf("payload[%s] = %v, want %v", k, m[k], v)
		}
	}
}

func TestEncodePush_LongBodyDropped(t *testing.T) {
	c := PushContent{Tag: "t1", Title: "Low balance", Body: strings.Repeat("x", 4000), URL: "/account/a1", Expires: 1765555200}
	b, err := encodePush(c)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) > maxPushPayload {
		t.Fatalf("payload is %d bytes", len(b))
	}
	m := decodePayload(t, b)
	if _, ok := m["body"]; ok {
		t.Fatalf("body kept: %v", m)
	}
	if m["tag"] != "t1" || m["title"] != "Low balance" || m["url"] != "/account/a1" || m["expires"] != float64(1765555200) || m["v"] != float64(1) {
		t.Fatalf("payload = %v", m)
	}

	c.Title = strings.Repeat("y", 4000)
	if _, err := encodePush(c); err == nil {
		t.Fatal("an oversized payload without a body encoded")
	}
}

func TestPushTTL(t *testing.T) {
	now := time.Date(2026, 12, 10, 21, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		deadline time.Time
		secs     int
		ok       bool
	}{
		{now.Add(time.Hour), 3600, true},
		{now.Add(time.Minute + 900*time.Millisecond), 60, true},
		{now.Add(59*time.Second + 999*time.Millisecond), 59, false},
		{now, 0, false},
		{now.Add(-time.Minute), -60, false},
	} {
		secs, ok := pushTTL(now, tc.deadline)
		if ok != tc.ok || (ok && secs != tc.secs) {
			t.Errorf("pushTTL(%s) = %d, %v; want %d, %v", tc.deadline.Sub(now), secs, ok, tc.secs, tc.ok)
		}
	}
}

func TestRenderReminderPush(t *testing.T) {
	id := vo.NewId()
	expires := time.Date(2026, 12, 10, 21, 0, 0, 0, time.UTC)
	c := RenderReminderPush("en", id, expires)
	want := PushContent{
		Tag: id.String(), Title: "Anything to log today?",
		Body: "You haven't added any spending today. It takes a minute.",
		URL:  "/?add=transaction&src=push", Expires: expires.Unix(),
	}
	if c != want {
		t.Fatalf("content = %+v, want %+v", c, want)
	}
	if ru := RenderReminderPush("ru", id, expires); ru.Title == c.Title || ru.Body == c.Body || ru.URL != c.URL {
		t.Fatalf("ru content = %+v", ru)
	}
}
