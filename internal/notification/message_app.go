package notification

import (
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/econumo/econumo/internal/infra/i18n"
	"github.com/econumo/econumo/internal/shared/vo"
)

// AppMessageFacts is what an app's notification says. Name is the app's
// manifest name, Text the app's own words.
type AppMessageFacts struct {
	ClientID   vo.Id
	Name, Text string
	Path       string
}

// AppLinkPath is the app's page in the SPA, opening path inside its frame.
func AppLinkPath(clientID vo.Id, path string) string {
	link := "/apps/" + clientID.String()
	if path == "" {
		return link
	}
	return link + "?p=" + url.QueryEscape(path)
}

// AppBaseURL is ECONUMO_URL keeping only its scheme, host and path, like
// InboxURL: credentials, a query or a fragment never reach a chat.
func AppBaseURL(appURL string) string {
	if appURL == "" {
		return ""
	}
	u, err := url.Parse(appURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	clean := url.URL{Scheme: u.Scheme, Host: u.Host, Path: strings.TrimRight(u.Path, "/")}
	return clean.String()
}

// RenderAppNotification is an app's notification as plain text: Econumo's
// attribution line first, so the app's text can never pass for Econumo's own.
// The text is joined as is, never through a catalogue template, where a
// placeholder in it would be substituted.
func RenderAppNotification(lang string, f AppMessageFacts, baseURL string) string {
	text := appTitle(lang, f) + "\n" + appBody(f.Text)
	if baseURL == "" {
		return text
	}
	return text + "\n" + i18n.T(lang, "notifications.app.open", map[string]any{"url": baseURL + AppLinkPath(f.ClientID, f.Path)})
}

func RenderAppPush(lang string, f AppMessageFacts, notificationID vo.Id, expires time.Time) PushContent {
	return PushContent{
		Tag:     notificationID.String(),
		Title:   appTitle(lang, f),
		Body:    appBody(f.Text),
		URL:     AppLinkPath(f.ClientID, f.Path),
		Expires: expires.Unix(),
	}
}

func appTitle(lang string, f AppMessageFacts) string {
	return i18n.T(lang, "notifications.app.title", map[string]any{"name": CleanName(f.Name)})
}

// appBody drops what validation already refuses, so a row stored under an
// older rule still renders on one line; the zero-width joiner of emoji stays.
// Nothing is cut: the stored text is at most 200 runes.
func appBody(text string) string {
	return strings.Map(func(r rune) rune {
		if r != '\u200d' && unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) {
			return -1
		}
		return r
	}, text)
}
