package webpush

import (
	"strings"
	"testing"
)

func TestNormalizeEndpoint(t *testing.T) {
	accept := map[string]string{
		"https://fcm.googleapis.com/fcm/send/abc":                  "https://fcm.googleapis.com/fcm/send/abc",
		"https://web.push.apple.com/QK?x=1":                        "https://web.push.apple.com/QK?x=1",
		"https://wns2-par02p.notify.windows.com/w/?token=a":        "https://wns2-par02p.notify.windows.com/w/?token=a",
		"https://updates.push.services.mozilla.com:443/wpush/v2/x": "https://updates.push.services.mozilla.com/wpush/v2/x",
		"HTTPS://FCM.GOOGLEAPIS.COM/x":                             "https://fcm.googleapis.com/x",
		"https://push.apple.com/a%2Fb/C?q=%20Z&y=":                 "https://push.apple.com/a%2Fb/C?q=%20Z&y=",
	}
	for in, want := range accept {
		got, err := NormalizeEndpoint(in)
		if err != nil {
			t.Errorf("%s rejected: %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("%s normalized to %s, want %s", in, got, want)
		}
	}

	reject := []string{
		"http://fcm.googleapis.com/x",
		"https://evilfcm.googleapis.com.attacker.test/x",
		"https://xfcm.googleapis.com/x",
		"https://u:p@fcm.googleapis.com/x",
		"https://fcm.googleapis.com:8443/x",
		"https://fcm.googleapis.com/x#f",
		"https://fcm.googleapis.com/x#",
		"https://127.0.0.1/x",
		"/relative",
		"",
		"https:///x",
		"https://fcm.googleapis.com./x",
		"https://a..fcm.googleapis.com/x",
		"https://[::1]/x",
		"https://fcm.googleapis.com/a b",
		"https://fcm%2egoogleapis.com/x",
		"wss://fcm.googleapis.com/x",
		"https://googleapis.com/x",
	}
	for _, in := range reject {
		if got, err := NormalizeEndpoint(in); err == nil {
			t.Errorf("%q accepted as %q", in, got)
		} else if len(in) > 4 && strings.Contains(err.Error(), in) {
			t.Errorf("error for %q echoes the input: %v", in, err)
		}
	}
}

func TestAudience(t *testing.T) {
	cases := map[string]string{
		"https://fcm.googleapis.com/fcm/send/abc": "https://fcm.googleapis.com",
		"https://web.push.apple.com/QK?x=1":       "https://web.push.apple.com",
		"https://example.com:8443/x":              "https://example.com:8443",
	}
	for in, want := range cases {
		if got := Audience(in); got != want {
			t.Errorf("Audience(%s) = %s, want %s", in, got, want)
		}
	}
}
