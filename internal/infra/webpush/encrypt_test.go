package webpush

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"strings"
	"testing"
)

func b64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.RawURLEncoding.DecodeString(strings.Join(strings.Fields(s), ""))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestEncryptWith_RFC8291(t *testing.T) {
	uaPub := b64(t, "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4")
	auth := b64(t, "BTBZMqHH6r4Tts7J_aSIgg")
	asPrivB := b64(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw")
	salt := b64(t, "DGv6ra1nlYgDCS1FRnbzlw")
	plaintext := []byte("When I grow up, I want to be a watermelon")
	want := b64(t, `DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27ml
mlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPT
pK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN`)
	if len(want) != 144 {
		t.Fatalf("vector length %d", len(want))
	}

	uaPublic, err := ecdh.P256().NewPublicKey(uaPub)
	if err != nil {
		t.Fatal(err)
	}
	asPriv, err := ecdh.P256().NewPrivateKey(asPrivB)
	if err != nil {
		t.Fatal(err)
	}

	secret, err := asPriv.ECDH(uaPublic)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(secret, b64(t, "kyrL1jIIOHEzg3sM2ZWRHDRB62YACZhhSlknJ672kSs")) {
		t.Fatal("ecdh_secret mismatch")
	}
	k, err := deriveKeys(secret, auth, salt, uaPublic.Bytes(), asPriv.PublicKey().Bytes())
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ got, want []byte }{
		"PRK_key": {k.prkKey, b64(t, "Snr3JMxaHVDXHWJn5wdC52WjpCtd2EIEGBykDcZW32k")},
		"IKM":     {k.ikm, b64(t, "S4lYMb_L0FxCeq0WhDx813KgSYqU26kOyzWUdsXYyrg")},
		"PRK":     {k.prk, b64(t, "09_eUZGrsvxChDCGRCdkLiDXrReGOEVeSCdCcPBSJSc")},
		"CEK":     {k.cek, b64(t, "oIhVW04MRdy2XN9CiKLxTg")},
		"NONCE":   {k.nonce, b64(t, "4h_95klXJ5E_qnoN")},
	} {
		if !bytes.Equal(c.got, c.want) {
			t.Errorf("%s mismatch: %x", name, c.got)
		}
	}

	got, err := encryptWith(plaintext, uaPublic, auth, asPriv, salt)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("body mismatch:\n got %x\nwant %x", got, want)
	}
}

func TestEncrypt_RoundTrip(t *testing.T) {
	uaPriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	if _, err := rand.Read(auth); err != nil {
		t.Fatal(err)
	}
	msg := []byte(`{"title":"Низкий баланс"}`)

	a, err := Encrypt(msg, uaPriv.PublicKey(), auth)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Encrypt(msg, uaPriv.PublicKey(), auth)
	if err != nil {
		t.Fatal(err)
	}
	got, err := decrypt(a, uaPriv, auth)
	if err != nil || !bytes.Equal(got, msg) {
		t.Fatalf("round trip: %q %v", got, err)
	}
	raw, err := decryptRaw(a, uaPriv, auth)
	if err != nil || raw[len(raw)-1] != 0x02 || len(raw) != len(msg)+1 {
		t.Fatalf("delimiter: %v", err)
	}
	if rs := binary.BigEndian.Uint32(a[16:20]); rs != 4096 {
		t.Fatalf("rs %d", rs)
	}
	if a[20] != 65 {
		t.Fatalf("idlen %d", a[20])
	}
	if bytes.Equal(a[:16], b[:16]) {
		t.Fatal("salt reused")
	}
	if bytes.Equal(a[21:86], b[21:86]) {
		t.Fatal("keyid reused")
	}
}

func TestEncrypt_TooLarge(t *testing.T) {
	uaPriv, _ := ecdh.P256().GenerateKey(rand.Reader)
	auth := make([]byte, 16)
	if _, err := Encrypt(make([]byte, 4096-17+1), uaPriv.PublicKey(), auth); err == nil {
		t.Fatal("oversize plaintext accepted")
	}
	if _, err := Encrypt(make([]byte, 4096-17), uaPriv.PublicKey(), auth); err != nil {
		t.Fatal(err)
	}
}

func TestParseSubscriptionKeys(t *testing.T) {
	uaPriv, _ := ecdh.P256().GenerateKey(rand.Reader)
	pub := uaPriv.PublicKey().Bytes()
	good := base64.RawURLEncoding.EncodeToString(pub)
	auth16 := make([]byte, 16)
	a := base64.RawURLEncoding.EncodeToString(auth16)

	if k, au, err := ParseSubscriptionKeys(good, a); err != nil || !k.Equal(uaPriv.PublicKey()) || len(au) != 16 {
		t.Fatalf("valid: %v", err)
	}
	if _, _, err := ParseSubscriptionKeys(base64.URLEncoding.EncodeToString(pub), base64.URLEncoding.EncodeToString(auth16)); err != nil {
		t.Fatalf("padded: %v", err)
	}
	off := append([]byte(nil), pub...)
	off[64] ^= 0x01
	cases := map[string][2]string{
		"off curve": {base64.RawURLEncoding.EncodeToString(off), a},
		"64 bytes":  {base64.RawURLEncoding.EncodeToString(pub[:64]), a},
		"auth 15":   {good, base64.RawURLEncoding.EncodeToString(auth16[:15])},
		"auth 17":   {good, base64.RawURLEncoding.EncodeToString(make([]byte, 17))},
		"not b64":   {"!!!", a},
	}
	for name, c := range cases {
		if _, _, err := ParseSubscriptionKeys(c[0], c[1]); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}
