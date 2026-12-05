package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const sentinelToken = "1:SENTINELSECRET"

func serve(t *testing.T, h http.HandlerFunc) Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return New(sentinelToken, srv.Client(), srv.URL)
}

func dnsFailingClient() *http.Client {
	return &http.Client{Transport: &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		return nil, &net.OpError{Op: "dial", Err: &net.DNSError{Err: "no such host", Name: "x.invalid"}}
	}}}
}

func reply(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func TestClient_ClassifiesStatus(t *testing.T) {
	cases := []struct {
		status int
		want   error
	}{
		{403, ErrBlocked}, {409, ErrConflict}, {429, ErrTemporary},
		{400, ErrPermanent}, {401, ErrPermanent}, {404, ErrPermanent},
		{408, ErrUnknown}, {500, ErrUnknown}, {502, ErrUnknown}, {504, ErrUnknown},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			c := serve(t, reply(tc.status, `{"ok":false,"description":"boom `+sentinelToken+`"}`))
			err := c.SendMessage(context.Background(), 5, "hi")
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v want %v", err, tc.want)
			}
		})
	}
}

func TestClient_BodyErrorCodeOnHTTP200(t *testing.T) {
	c := serve(t, reply(200, `{"ok":false,"error_code":403,"description":"x"}`))
	if err := c.SendMessage(context.Background(), 5, "hi"); !errors.Is(err, ErrBlocked) {
		t.Fatalf("got %v", err)
	}
	c = serve(t, reply(200, `not json`))
	if err := c.SendMessage(context.Background(), 5, "hi"); !errors.Is(err, ErrUnknown) {
		t.Fatalf("got %v", err)
	}
}

func TestClient_RetryAfter(t *testing.T) {
	c := serve(t, reply(429, `{"ok":false,"error_code":429,"parameters":{"retry_after":7}}`))
	err := c.SendMessage(context.Background(), 5, "hi")
	var ra *RetryAfterError
	if !errors.As(err, &ra) || ra.After != 7*time.Second || !errors.Is(err, ErrTemporary) {
		t.Fatalf("got %v", err)
	}
}

func TestClient_ErrorsNeverContainToken(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })

	var errs []error
	for _, status := range []int{400, 403, 409, 429, 500} {
		c := serve(t, reply(status, `{"ok":false,"description":"`+sentinelToken+`"}`))
		errs = append(errs, c.SendMessage(context.Background(), 5, "hi"))
		_, err := c.GetMe(context.Background())
		errs = append(errs, err)
		_, err = c.GetUpdates(context.Background(), nil, time.Second)
		errs = append(errs, err)
	}

	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	_ = ln.Close()
	refused := New(sentinelToken, &http.Client{}, "http://"+addr)
	errs = append(errs, refused.SendMessage(context.Background(), 5, "hi"))

	hang := serve(t, func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	errs = append(errs, hang.SendMessage(ctx, 5, "hi"))

	dns := New(sentinelToken, dnsFailingClient(), "http://x.invalid")
	errs = append(errs, dns.SendMessage(context.Background(), 5, "hi"))

	bad := New(sentinelToken, &http.Client{}, "http://bad host")
	errs = append(errs, bad.SendMessage(context.Background(), 5, "hi"))

	for i, err := range errs {
		if err == nil {
			t.Fatalf("error %d is nil", i)
		}
		if strings.Contains(err.Error(), "SENTINELSECRET") {
			t.Fatalf("error %d leaks token: %v", i, err)
		}
	}
	if strings.Contains(logs.String(), "SENTINELSECRET") {
		t.Fatalf("logs leak token: %s", logs.String())
	}
}

func TestClient_TransportClassification(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	_ = ln.Close()
	err := New(sentinelToken, &http.Client{}, "http://"+addr).SendMessage(context.Background(), 5, "hi")
	if !errors.Is(err, ErrTemporary) {
		t.Fatalf("refused: %v", err)
	}

	err = New(sentinelToken, dnsFailingClient(), "http://x.invalid").SendMessage(context.Background(), 5, "hi")
	if !errors.Is(err, ErrTemporary) {
		t.Fatalf("dns: %v", err)
	}

	hang := serve(t, func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := hang.SendMessage(ctx, 5, "hi"); !errors.Is(err, ErrUnknown) {
		t.Fatalf("timeout after write: %v", err)
	}

	reset := serve(t, func(w http.ResponseWriter, r *http.Request) {
		conn, _, _ := w.(http.Hijacker).Hijack()
		_ = conn.Close()
	})
	if err := reset.SendMessage(context.Background(), 5, "hi"); !errors.Is(err, ErrUnknown) {
		t.Fatalf("reset: %v", err)
	}

	tlsSrv := httptest.NewTLSServer(reply(200, `{"ok":true,"result":true}`))
	t.Cleanup(tlsSrv.Close)
	if err := New(sentinelToken, &http.Client{}, tlsSrv.URL).SendMessage(context.Background(), 5, "hi"); !errors.Is(err, ErrTemporary) {
		t.Fatalf("tls untrusted: %v", err)
	}
}

func TestClient_RedirectNotFollowed(t *testing.T) {
	var hits int
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
	t.Cleanup(other.Close)
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusTemporaryRedirect)
	})
	if err := c.SendMessage(context.Background(), 5, "hi"); !errors.Is(err, ErrUnknown) {
		t.Fatalf("got %v", err)
	}
	if hits != 0 {
		t.Fatal("redirect followed")
	}
}

func TestClient_PreWriteErrorsAreTemporary(t *testing.T) {
	c := New(sentinelToken, &http.Client{Transport: &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		return nil, &net.OpError{Op: "dial", Err: errors.New("network is unreachable")}
	}}}, "http://x.invalid")
	if err := c.SendMessage(context.Background(), 5, "hi"); !errors.Is(err, ErrTemporary) {
		t.Fatalf("got %v", err)
	}
}

func TestClient_GetUpdatesOmitsOffsetWhenNil(t *testing.T) {
	var got map[string]any
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/bot"+sentinelToken+"/getUpdates" {
			t.Errorf("path %s", r.URL.Path)
		}
		got = map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = io.WriteString(w, `{"ok":true,"result":[]}`)
	})
	if _, err := c.GetUpdates(context.Background(), nil, 25*time.Second); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["offset"]; ok {
		t.Fatalf("offset sent: %v", got)
	}
	if got["timeout"] != float64(25) {
		t.Fatalf("timeout %v", got["timeout"])
	}
	off := int64(0)
	if _, err := c.GetUpdates(context.Background(), &off, time.Second); err != nil {
		t.Fatal(err)
	}
	if v, ok := got["offset"]; !ok || v != float64(0) {
		t.Fatalf("zero offset not sent: %v", got)
	}
}

func TestClient_PrivateChatParsing(t *testing.T) {
	c := serve(t, reply(200, `{"ok":true,"result":[
	 {"update_id":10,"message":{"text":"/start abc","chat":{"id":42,"type":"private"},"from":{"first_name":"Ann","last_name":"Lee","username":"al"}}},
	 {"update_id":11,"message":{"text":"hi","chat":{"id":-7,"type":"group"},"from":{"first_name":"","username":"bob"}}},
	 {"update_id":12}]}`))
	ups, err := c.GetUpdates(context.Background(), nil, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	want := []Update{
		{ID: 10, ChatID: 42, ChatType: "private", FromName: "Ann Lee", Text: "/start abc"},
		{ID: 11, ChatID: -7, ChatType: "group", FromName: "bob", Text: "hi"},
		{ID: 12},
	}
	if len(ups) != len(want) {
		t.Fatalf("got %+v", ups)
	}
	for i := range want {
		if ups[i] != want[i] {
			t.Fatalf("%d: got %+v want %+v", i, ups[i], want[i])
		}
	}
}

func TestClient_GetMeAndSend(t *testing.T) {
	var sent map[string]any
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/getMe") {
			_, _ = io.WriteString(w, `{"ok":true,"result":{"id":99,"username":"econumo_bot"}}`)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&sent)
		_, _ = io.WriteString(w, `{"ok":true,"result":{}}`)
	})
	me, err := c.GetMe(context.Background())
	if err != nil || me != (Bot{ID: 99, Username: "econumo_bot"}) {
		t.Fatalf("%+v %v", me, err)
	}
	if err := c.SendMessage(context.Background(), 42, "hello"); err != nil {
		t.Fatal(err)
	}
	if sent["chat_id"] != "42" || sent["text"] != "hello" {
		t.Fatalf("%v", sent)
	}
}

func TestFake(t *testing.T) {
	f := NewFake(Bot{ID: 1, Username: "b"})
	f.QueueSendError(ErrTemporary)
	f.QueueUpdates(Update{ID: 1}, Update{ID: 2})
	if err := f.SendMessage(context.Background(), 3, "a"); !errors.Is(err, ErrTemporary) {
		t.Fatal(err)
	}
	if err := f.SendMessage(context.Background(), 3, "b"); err != nil {
		t.Fatal(err)
	}
	if s := f.Sent(); len(s) != 1 || s[0] != (SentMessage{3, "b"}) {
		t.Fatalf("%v", s)
	}
	off := int64(2)
	if u, _ := f.GetUpdates(context.Background(), &off, 0); len(u) != 1 || u[0].ID != 2 {
		t.Fatalf("%v", u)
	}
}

func lowerCap(t *testing.T, n int) {
	t.Helper()
	old := maxResponseBytes
	maxResponseBytes = n
	t.Cleanup(func() { maxResponseBytes = old })
}

func longUpdate(id int) string {
	return fmt.Sprintf(`{"update_id":%d,"message":{"text":%q,"chat":{"id":%d,"type":"private"}}}`, id, strings.Repeat("x", 400), id)
}

func TestClient_GetUpdatesSendsLimitAndHalvesItOverTheCap(t *testing.T) {
	lowerCap(t, 2000)
	var limits []float64
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		var got map[string]any
		_ = json.NewDecoder(r.Body).Decode(&got)
		limit, _ := got["limit"].(float64)
		limits = append(limits, limit)
		items := make([]string, int(limit))
		for i := range items {
			items[i] = longUpdate(100 + i)
		}
		_, _ = io.WriteString(w, `{"ok":true,"result":[`+strings.Join(items, ",")+`]}`)
	})
	ups, err := c.GetUpdates(context.Background(), nil, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(limits) != "[20 10 5 2]" {
		t.Fatalf("limits = %v", limits)
	}
	if len(ups) != 2 || ups[0].ID != 100 || ups[1].ID != 101 || ups[0].ChatID != 100 {
		t.Fatalf("updates = %+v", ups)
	}
}

func TestClient_GetUpdatesSingleUpdateOverTheCapKeepsItsID(t *testing.T) {
	lowerCap(t, 200)
	calls := 0
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = io.WriteString(w, `{"ok":true,"result":[`+longUpdate(77)+`]}`)
	})
	ups, err := c.GetUpdates(context.Background(), nil, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 5 || len(ups) != 1 || ups[0] != (Update{ID: 77}) {
		t.Fatalf("calls %d, updates %+v", calls, ups)
	}
}

func TestClient_OtherMethodsOverTheCapAreUnknown(t *testing.T) {
	lowerCap(t, 50)
	c := serve(t, reply(200, `{"ok":true,"result":{"id":1,"username":"`+strings.Repeat("b", 100)+`"}}`))
	if _, err := c.GetMe(context.Background()); !errors.Is(err, ErrUnknown) {
		t.Fatalf("err = %v", err)
	}
}

func TestClient_UnreadableUpdateKeepsItsID(t *testing.T) {
	c := serve(t, reply(200, `{"ok":true,"result":[
	 {"update_id":10,"message":{"text":"hi","chat":{"id":"not-a-number","type":"private"}}},
	 {"no_id":true},
	 {"update_id":11,"message":{"text":"ok","chat":{"id":5,"type":"private"}}}]}`))
	ups, err := c.GetUpdates(context.Background(), nil, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(ups) != 2 || ups[0] != (Update{ID: 10}) || ups[1].ID != 11 || ups[1].ChatID != 5 {
		t.Fatalf("updates = %+v", ups)
	}
}
