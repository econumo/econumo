package authserver

import (
	"bytes"
	"context"
	"errors"
	"mime"
	"net/http"
	"slices"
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
// takes a plain http website in the manifest (an app installed by address
// while that switch is on).
type FetchPolicy struct {
	AllowPrivate, AllowHTTP bool
}

var (
	ErrManifestUnavailable = errors.New("the app could not be reached")
	ErrManifestInvalid     = errors.New("the app's manifest is not valid")
)

const manifestFetchTimeout = 10 * time.Second

var pngSignature = []byte("\x89PNG\r\n\x1a\n")

type httpManifestFetcher struct {
	guarded, trusted *http.Client
}

// NewHTTPManifestFetcher uses seam for both kinds of fetch when it is set
// (tests); nil builds the guarded and the trusted safefetch clients.
func NewHTTPManifestFetcher(seam *http.Client) ManifestFetcher {
	if seam != nil {
		return &httpManifestFetcher{guarded: seam, trusted: seam}
	}
	opts := safefetch.Options{Timeout: manifestFetchTimeout, SameOriginRedirects: 3}
	guarded := safefetch.NewClient(opts)
	opts.AllowPrivate = true
	return &httpManifestFetcher{guarded: guarded, trusted: safefetch.NewClient(opts)}
}

// FetchManifest returns only the two sentinel errors: the underlying ones can
// carry the address.
func (f *httpManifestFetcher) FetchManifest(ctx context.Context, origin string, policy FetchPolicy) (model.FetchedApp, error) {
	c := f.guarded
	if policy.AllowPrivate {
		c = f.trusted
	}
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
	if m.Logo != "" {
		app.Logo = fetchLogo(ctx, c, origin+m.Logo)
	}
	return app, nil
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
