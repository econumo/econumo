package oidc_test

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/infra/oidc"
)

func testSealer(t *testing.T, fill byte) *oidc.TokenSealer {
	t.Helper()
	s, err := oidc.NewTokenSealer(bytes.Repeat([]byte{fill}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestTokenSealer_RoundTrip(t *testing.T) {
	s := testSealer(t, 1)
	sealed, err := s.Seal("r.secret-refresh", "row-1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(sealed, "v1:") || strings.Contains(sealed, "secret-refresh") {
		t.Fatalf("sealed form = %q", sealed)
	}
	again, _ := s.Seal("r.secret-refresh", "row-1")
	if again == sealed {
		t.Fatal("two seals of one token are identical: the nonce is not random")
	}
	got, err := s.Open(sealed, "row-1")
	if err != nil || got != "r.secret-refresh" {
		t.Fatalf("Open = %q, %v", got, err)
	}
}

func TestTokenSealer_RejectsAnotherRow(t *testing.T) {
	s := testSealer(t, 1)
	sealed, _ := s.Seal("tok", "row-1")
	if _, err := s.Open(sealed, "row-2"); err == nil {
		t.Fatal("a ciphertext copied to another row decrypted")
	}
}

func TestTokenSealer_RejectsTamperingAndOtherKeys(t *testing.T) {
	s := testSealer(t, 1)
	sealed, _ := s.Seal("tok", "row-1")
	raw, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(sealed, "v1:"))
	raw[len(raw)-1] ^= 0x01
	tampered := "v1:" + base64.StdEncoding.EncodeToString(raw)
	for name, in := range map[string]string{
		"tampered":   tampered,
		"no prefix":  strings.TrimPrefix(sealed, "v1:"),
		"v2":         "v2:" + strings.TrimPrefix(sealed, "v1:"),
		"not base64": "v1:%%%",
		"too short":  "v1:" + base64.StdEncoding.EncodeToString([]byte("short")),
	} {
		if _, err := s.Open(in, "row-1"); err == nil {
			t.Errorf("%s: opened", name)
		}
	}
	if _, err := testSealer(t, 2).Open(sealed, "row-1"); err == nil {
		t.Error("another key opened the ciphertext")
	}
}

func TestNewTokenSealer_RequiresA32ByteKey(t *testing.T) {
	for _, n := range []int{0, 16, 31, 33} {
		if _, err := oidc.NewTokenSealer(make([]byte, n)); err == nil {
			t.Errorf("a %d-byte key was accepted", n)
		}
	}
}
