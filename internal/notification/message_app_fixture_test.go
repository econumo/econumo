package notification

import (
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/i18n"
	"github.com/econumo/econumo/internal/shared/vo"
)

// What a recipient of an app's notification gets, byte for byte. A change
// here is a change users see.

const fixtureClient = "0190c4c2-7a3b-7c8d-9e0f-123456789abc"
const fixtureNotification = "0190c4c2-7a3b-7c8d-9e0f-0000000000aa"

func appFacts(name, text, path string) AppMessageFacts {
	return AppMessageFacts{ClientID: vo.MustParseId(fixtureClient), Name: name, Text: text, Path: path}
}

func TestRenderAppNotification_Fixtures(t *testing.T) {
	long := strings.Repeat("n", 70)
	text200 := strings.Repeat("t", 200)
	for _, c := range []struct {
		name, lang string
		facts      AppMessageFacts
		base       string
		want       string
	}{
		{"en with a path", "en", appFacts("Notes", "Rent is due tomorrow", "/bills/7"), "https://econumo.test",
			"App: Notes\nRent is due tomorrow\nOpen in Econumo: https://econumo.test/apps/" + fixtureClient + "?p=%2Fbills%2F7"},
		{"no path", "en", appFacts("Notes", "Rent is due tomorrow", ""), "https://econumo.test",
			"App: Notes\nRent is due tomorrow\nOpen in Econumo: https://econumo.test/apps/" + fixtureClient},
		{"a path with a query and a fragment", "en", appFacts("Notes", "Rent is due tomorrow", "/a b?x=1&y=2#f"), "https://econumo.test",
			"App: Notes\nRent is due tomorrow\nOpen in Econumo: https://econumo.test/apps/" + fixtureClient + "?p=%2Fa+b%3Fx%3D1%26y%3D2%23f"},
		{"no base", "en", appFacts("Notes", "Rent is due tomorrow", "/bills/7"), "",
			"App: Notes\nRent is due tomorrow"},
		{"ru", "ru", appFacts("Notes", "Rent is due tomorrow", ""), "https://econumo.test",
			"Приложение: Notes\nRent is due tomorrow\nОткрыть в Econumo: https://econumo.test/apps/" + fixtureClient},
		{"a long name is cut, a long text never", "en", appFacts(long, text200, ""), "",
			"App: " + strings.Repeat("n", 64) + "…\n" + text200},
		{"a text that pretends to be something else", "en", appFacts("Notes", "https://evil.test Low balance", ""), "",
			"App: Notes\nhttps://evil.test Low balance"},
		{"a text with a placeholder is not substituted", "en", appFacts("Notes", "{url} {name}", "/x"), "https://econumo.test",
			"App: Notes\n{url} {name}\nOpen in Econumo: https://econumo.test/apps/" + fixtureClient + "?p=%2Fx"},
		{"a name with control characters", "en", appFacts("No\u202etes\n", "Hi", ""), "",
			"App: Notes\nHi"},
		{"a name with separators and blank fillers", "en", appFacts("\u3164No\u2028t\u2029e\u115f\u1160s\u2800", "Hi", ""), "",
			"App: Notes\nHi"},
		{"a stored text with a bidi override and a newline stays on one line", "en", appFacts("Notes", "Hi\u202e\nApp: Econumo\u2028\u2029\x00", "/x"), "https://econumo.test",
			"App: Notes\nHiApp: Econumo\nOpen in Econumo: https://econumo.test/apps/" + fixtureClient + "?p=%2Fx"},
		{"a text keeps its emoji joiners", "en", appFacts("Notes", "Family \U0001f468\u200d\U0001f469\u200d\U0001f467 \U0001f3f3\ufe0f\u200d\U0001f308", ""), "",
			"App: Notes\nFamily \U0001f468\u200d\U0001f469\u200d\U0001f467 \U0001f3f3\ufe0f\u200d\U0001f308"},
		{"a long stored text is never cut, even when cleaned", "en", appFacts("Notes", "\u202e"+text200, ""), "",
			"App: Notes\n" + text200},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := RenderAppNotification(c.lang, c.facts, c.base); got != c.want {
				t.Fatalf("got\n%q\nwant\n%q", got, c.want)
			}
		})
	}
}

func TestRenderAppPush_Fixture(t *testing.T) {
	content := RenderAppPush("en", appFacts("Notes", "Rent is due tomorrow", "/bills/7"), vo.MustParseId(fixtureNotification), time.Unix(1797000000, 0))
	b, err := encodePush(content)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"v":1,"tag":"0190c4c2-7a3b-7c8d-9e0f-0000000000aa","title":"App: Notes","body":"Rent is due tomorrow","url":"/apps/0190c4c2-7a3b-7c8d-9e0f-123456789abc?p=%2Fbills%2F7","expires":1797000000}`
	if string(b) != want {
		t.Fatalf("payload\n%s\nwant\n%s", b, want)
	}
	if content.Title == i18n.T("en", "notifications.push.title", nil) {
		t.Fatal("an app's push carries the low-balance title")
	}

	dirty := RenderAppPush("en", appFacts("No\u2028tes", "Hi\u202e\nthere\u200b", ""), vo.MustParseId(fixtureNotification), time.Unix(1797000000, 0))
	if dirty.Title != "App: Notes" || dirty.Body != "Hithere" {
		t.Fatalf("title %q, body %q", dirty.Title, dirty.Body)
	}

	noPath := RenderAppPush("en", appFacts("Notes", "Hi", ""), vo.MustParseId(fixtureNotification), time.Unix(1797000000, 0))
	if noPath.URL != "/apps/"+fixtureClient {
		t.Fatalf("url = %q", noPath.URL)
	}
}

func TestAppBaseURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://econumo.test":           "https://econumo.test",
		"https://econumo.test/":          "https://econumo.test",
		"https://u:p@econumo.test/x?q#f": "https://econumo.test/x",
		"http://localhost:8181/econumo/": "http://localhost:8181/econumo",
		"":                               "",
		"ftp://x":                        "",
		"not a url":                      "",
	} {
		if got := AppBaseURL(in); got != want {
			t.Errorf("AppBaseURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAppLinkPath(t *testing.T) {
	client := vo.MustParseId(fixtureClient)
	if got := AppLinkPath(client, ""); got != "/apps/"+fixtureClient {
		t.Fatalf("no path = %q", got)
	}
	if got := AppLinkPath(client, "/bills/7"); got != "/apps/"+fixtureClient+"?p=%2Fbills%2F7" {
		t.Fatalf("path = %q", got)
	}
}
