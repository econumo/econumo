package main

import (
	"crypto/rand"
	"encoding/base64"
)

// newDesktopKey is the per-launch secret that proves a request comes from the
// app's own window. It lives only in memory and the window's URL fragment,
// which browsers never send to the server.
func newDesktopKey() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func windowURL(port, key string) string {
	return "http://127.0.0.1:" + port + "/#desktop-key=" + key
}
