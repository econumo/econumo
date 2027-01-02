// Package bridgevectors checks the encrypted answers of the Econumo bridge
// protocol (docs/econumo-bridges.md) against vectors shared with the web suite.
package bridgevectors

import (
	"bytes"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/hpke"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

const vectorsPath = "../../../docs/econumo-bridges-vectors.json"

type vectors struct {
	Note       string        `json:"note"`
	BridgeKey  string        `json:"bridge_key"`
	PrivateKey string        `json:"private_key"`
	AnswerKey  string        `json:"answer_key"`
	Cases      []*vectorCase `json:"cases"`
}

type vectorCase struct {
	Name         string `json:"name"`
	Service      string `json:"service"`
	ConnectionID string `json:"connection_id"`
	Session      string `json:"session"`
	Ask          string `json:"ask"`
	Answers      string `json:"answers"`
	SealedByGo   string `json:"sealed_by_go"`
	SealedByWeb  string `json:"sealed_by_web"`
}

func (c vectorCase) info() []byte {
	return []byte(strings.Join([]string{"econumo-bridge answers", c.Service, c.ConnectionID, c.Session, c.Ask}, "\n"))
}

func pad(text string) []byte {
	missing := (256 - len(text)%256) % 256
	return append([]byte(text), bytes.Repeat([]byte(" "), missing)...)
}

func load(t *testing.T) (*vectors, hpke.PrivateKey) {
	t.Helper()
	raw, err := os.ReadFile(vectorsPath)
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	key, err := ecdh.X25519().NewPrivateKey(decode(t, v.PrivateKey))
	if err != nil {
		t.Fatal(err)
	}
	private, err := hpke.NewDHKEMPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return &v, private
}

func decode(t *testing.T, s string) []byte {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func open(private hpke.PrivateKey, c vectorCase, sealed []byte) ([]byte, error) {
	return hpke.Open(private, hpke.HKDFSHA256(), hpke.AES256GCM(), c.info(), sealed)
}

func TestKeyPairFromBridgeKey(t *testing.T) {
	v, private := load(t)
	seed, err := hkdf.Key(sha256.New, []byte(v.BridgeKey), nil, "econumo-bridge answer key", 32)
	if err != nil {
		t.Fatal(err)
	}
	if got := base64.RawURLEncoding.EncodeToString(seed); got != v.PrivateKey {
		t.Errorf("private_key = %s, derived %s", v.PrivateKey, got)
	}
	if got := base64.RawURLEncoding.EncodeToString(private.PublicKey().Bytes()); got != v.AnswerKey {
		t.Errorf("answer_key = %s, derived %s", v.AnswerKey, got)
	}
}

func TestVectors(t *testing.T) {
	v, private := load(t)
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		for _, c := range v.Cases {
			sealed, err := hpke.Seal(private.PublicKey(), hpke.HKDFSHA256(), hpke.AES256GCM(), c.info(), pad(c.Answers))
			if err != nil {
				t.Fatal(err)
			}
			c.SealedByGo = base64.RawURLEncoding.EncodeToString(sealed)
		}
		var out bytes.Buffer
		enc := json.NewEncoder(&out)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(v); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(vectorsPath, out.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if len(v.Cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range v.Cases {
		t.Run(c.Name, func(t *testing.T) {
			for by, text := range map[string]string{"go": c.SealedByGo, "web": c.SealedByWeb} {
				sealed := decode(t, text)
				got, err := open(private, *c, sealed)
				if err != nil {
					t.Fatalf("sealed by %s: %v", by, err)
				}
				if !bytes.Equal(got, pad(c.Answers)) {
					t.Errorf("sealed by %s: got %q", by, got)
				}
				var answers map[string]string
				if err := json.Unmarshal(got, &answers); err != nil {
					t.Errorf("sealed by %s: %v", by, err)
				}
				for field, change := range map[string]func(*vectorCase){
					"service":       func(o *vectorCase) { o.Service += "x" },
					"connection_id": func(o *vectorCase) { o.ConnectionID += "1" },
					"session":       func(o *vectorCase) { o.Session += "x" },
					"ask":           func(o *vectorCase) { o.Ask += "x" },
				} {
					other := *c
					change(&other)
					if _, err := open(private, other, sealed); err == nil {
						t.Errorf("sealed by %s: opens with another %s", by, field)
					}
				}
			}
		})
	}
}
