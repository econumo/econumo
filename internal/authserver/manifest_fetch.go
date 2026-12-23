package authserver

import (
	"bytes"
	"context"
	"errors"
	"mime"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/econumo/econumo/icons"
	"github.com/econumo/econumo/internal/infra/safefetch"
	"github.com/econumo/econumo/internal/model"
)

type ManifestFetcher interface {
	FetchManifest(ctx context.Context, origin string, policy FetchPolicy) (model.FetchedApp, error)
}

// FetchPolicy: AllowPrivate skips the private-address guard (an operator's
// global app, or any app while ECONUMO_APPS_ALLOW_HTTP is on); AllowHTTP also
// takes a plain http website in the manifest, and marks the fetch as one of an
// address a user gave, so it never goes through the environment's proxy.
type FetchPolicy struct {
	AllowPrivate, AllowHTTP bool
}

var (
	ErrManifestUnavailable = errors.New("the app could not be reached")
	ErrManifestInvalid     = errors.New("the app's manifest is not valid")
)

const manifestFetchTimeout = 10 * time.Second

var pngSignature = []byte("\x89PNG\r\n\x1a\n")

// httpManifestFetcher: guarded for an address a user gave, trusted for an
// operator's global app (the environment's proxy kept), private for an address
// a user gave while ECONUMO_APPS_ALLOW_HTTP is on (no guard, no proxy).
type httpManifestFetcher struct {
	guarded, trusted, private *http.Client
}

// NewHTTPManifestFetcher uses seam for every kind of fetch when it is set
// (tests); nil builds the three safefetch clients.
func NewHTTPManifestFetcher(seam *http.Client) ManifestFetcher {
	if seam != nil {
		return &httpManifestFetcher{guarded: seam, trusted: seam, private: seam}
	}
	opts := safefetch.Options{Timeout: manifestFetchTimeout, SameOriginRedirects: 3}
	guarded := safefetch.NewClient(opts)
	opts.AllowPrivate = true
	trusted := safefetch.NewClient(opts)
	opts.NoProxy = true
	return &httpManifestFetcher{guarded: guarded, trusted: trusted, private: safefetch.NewClient(opts)}
}

func (f *httpManifestFetcher) client(policy FetchPolicy) *http.Client {
	switch {
	case !policy.AllowPrivate:
		return f.guarded
	case policy.AllowHTTP:
		return f.private
	}
	return f.trusted
}

// FetchManifest returns only the two sentinel errors: the underlying ones can
// carry the address.
func (f *httpManifestFetcher) FetchManifest(ctx context.Context, origin string, policy FetchPolicy) (model.FetchedApp, error) {
	c := f.client(policy)
	body, _, err := safefetch.Get(ctx, c, origin+model.AppManifestPath, "application/json", model.AppManifestMaxBytes)
	if errors.Is(err, safefetch.ErrTooLarge) {
		return model.FetchedApp{}, ErrManifestInvalid
	}
	if err != nil {
		return model.FetchedApp{}, ErrManifestUnavailable
	}
	parse := model.ParseAppManifest
	if policy.AllowHTTP {
		parse = model.ParseAppManifestAllowingHTTP
	}
	m, err := parse(body)
	if err != nil {
		return model.FetchedApp{}, ErrManifestInvalid
	}
	if m.Icon != "" && !slices.Contains(icons.Names, m.Icon) {
		m.Icon = ""
	}
	app := model.FetchedApp{Origin: origin, Manifest: m}
	// Side by side, so a slow reset page adds nothing to the install dialog's
	// wait for the logo.
	var wg sync.WaitGroup
	if m.Offline {
		wg.Go(func() {
			app.Manifest.Offline, app.OfflineUnknown = checkResetPage(ctx, c, origin)
		})
	}
	if m.Logo != "" {
		app.Logo = fetchLogo(ctx, c, origin+m.Logo)
	}
	wg.Wait()
	return app, nil
}

// noRedirects is c, guard and timeout included, that never follows a
// redirect.
func noRedirects(c *http.Client) *http.Client {
	r := *c
	r.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &r
}

// checkResetPage reports whether origin serves the reset page, or that it gave
// no answer to judge by (unknown): no response, or a status a retry may change.
func checkResetPage(ctx context.Context, c *http.Client, origin string) (ok, unknown bool) {
	// A redirect could lead into the scope of the worker the page must remove.
	body, contentType, err := safefetch.Get(ctx, noRedirects(c), origin+model.AppResetPath, "text/html", model.AppResetMaxBytes)
	var status *safefetch.StatusError
	switch {
	case errors.As(err, &status):
		code := status.Code
		return false, code == http.StatusRequestTimeout || code == http.StatusTooManyRequests || code/100 == 5
	case errors.Is(err, safefetch.ErrTooLarge):
		return false, false
	case err != nil:
		return false, true
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	return err == nil && mediaType == "text/html" && bytes.Contains(body, []byte(model.AppResetMarker)), false
}

func fetchLogo(ctx context.Context, c *http.Client, url string) *model.AppLogo {
	body, contentType, err := safefetch.Get(ctx, c, url, model.AppLogoSVG+", "+model.AppLogoPNG, model.AppLogoMaxBytes)
	if err != nil {
		return nil
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return nil
	}
	switch mediaType {
	case model.AppLogoSVG:
	case model.AppLogoPNG:
		if !bytes.HasPrefix(body, pngSignature) {
			return nil
		}
	default:
		return nil
	}
	return &model.AppLogo{Type: mediaType, Data: body}
}
