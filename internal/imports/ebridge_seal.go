package imports

import (
	"crypto/ecdh"
	"crypto/hpke"
	"encoding/base64"
	"errors"
)

const sealedConnectionPrefix = "v1."

var errConnectionKey = errors.New("the user's public key cannot be used")

// sealConnection encrypts what a bridge returned so that only the user's
// passphrase opens it (web/src/lib/importCrypto.ts). The connection id is part
// of it: a stored connection is worth nothing under another id.
func sealConnection(publicKey, connectionID, connection string) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(publicKey)
	if err != nil {
		return "", errConnectionKey
	}
	point, err := ecdh.X25519().NewPublicKey(raw)
	if err != nil {
		return "", errConnectionKey
	}
	key, err := hpke.NewDHKEMPublicKey(point)
	if err != nil {
		return "", errConnectionKey
	}
	sealed, err := hpke.Seal(key, hpke.HKDFSHA256(), hpke.AES256GCM(), []byte("econumo bridge connection\n"+connectionID), []byte(connection))
	if err != nil {
		return "", errConnectionKey
	}
	return sealedConnectionPrefix + base64.RawURLEncoding.EncodeToString(sealed), nil
}
