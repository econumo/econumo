// Package oauthhttp is the public HTTP edge of the OAuth authorization server:
// discovery metadata, dynamic client registration, the token endpoint, and
// what app servers call: the confirmation of a data deletion request and the
// introspection of an assistant's token.
// Responses are RFC 6749/7591/8414 JSON, not the API envelope.
package oauthhttp

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/econumo/econumo/internal/authserver"
	"github.com/econumo/econumo/internal/infra/ratelimit"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/reqctx"
)

const (
	ProtectedResourcePath    = "/.well-known/oauth-protected-resource"
	ProtectedResourceMCPPath = "/.well-known/oauth-protected-resource/mcp"
	AuthServerMetadataPath   = "/.well-known/oauth-authorization-server"
	RegisterPath             = "/oauth/register"
	TokenPath                = "/oauth/token"
	AppDataDeletionPath      = "/oauth/app-data-deletion"
	IntrospectPath           = "/oauth/introspect"
)

// Per-address budgets of refused calls: to AppDataDeletionPath, and to
// IntrospectPath with failed client authentication.
const (
	RateScopeAppDataDeletion = "oauth_app_data_deletion"
	RateScopeIntrospect      = "oauth_introspect"
)

const (
	maxBodyBytes      = 64 << 10
	codeInvalidClient = "invalid_client"
)

var errManyResources = &authserver.OAuthError{Status: http.StatusBadRequest, Code: "invalid_target", Description: "only one resource is supported"}

// Challenge is the WWW-Authenticate value for /mcp 401s; "" when the server is disabled.
func Challenge(svc *authserver.Service) string {
	if !svc.Enabled() {
		return ""
	}
	return `Bearer resource_metadata="` + svc.Issuer() + ProtectedResourceMCPPath + `", scope="` + authserver.Scope + `"`
}

// Handler serves the OAuth routes. limiter throttles refused calls to
// AppDataDeletionPath and IntrospectPath per client address; nil leaves them
// unthrottled.
func Handler(svc *authserver.Service, limiter *ratelimit.Limiter) http.Handler {
	h := &handler{svc: svc, limiter: limiter}
	mux := http.NewServeMux()
	for _, p := range []string{ProtectedResourcePath, ProtectedResourceMCPPath, AuthServerMetadataPath} {
		mux.HandleFunc("OPTIONS "+p, h.preflight)
	}
	mux.HandleFunc("GET "+ProtectedResourcePath, h.protectedResource)
	mux.HandleFunc("GET "+ProtectedResourceMCPPath, h.protectedResource)
	mux.HandleFunc("GET "+AuthServerMetadataPath, h.authServerMetadata)
	mux.HandleFunc("OPTIONS "+RegisterPath, h.preflight)
	mux.HandleFunc("POST "+RegisterPath, h.register)
	mux.HandleFunc("OPTIONS "+TokenPath, h.preflight)
	mux.HandleFunc("POST "+TokenPath, h.token)
	mux.HandleFunc("POST "+AppDataDeletionPath, h.confirmDataDeletion)
	mux.HandleFunc("POST "+IntrospectPath, h.introspect)
	return mux
}

type handler struct {
	svc     *authserver.Service
	limiter *ratelimit.Limiter
}

func (h *handler) preflight(w http.ResponseWriter, _ *http.Request) {
	setCORS(w)
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, MCP-Protocol-Version")
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) protectedResource(w http.ResponseWriter, _ *http.Request) {
	if !h.enabled(w) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"resource":                 h.svc.ResourceURL(),
		"authorization_servers":    []string{h.svc.Issuer()},
		"scopes_supported":         []string{authserver.Scope},
		"bearer_methods_supported": []string{"header"},
	})
}

func (h *handler) authServerMetadata(w http.ResponseWriter, _ *http.Request) {
	if !h.enabled(w) {
		return
	}
	iss := h.svc.Issuer()
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                        iss,
		"authorization_endpoint":                        iss + "/oauth/authorize",
		"token_endpoint":                                iss + TokenPath,
		"registration_endpoint":                         iss + RegisterPath,
		"response_types_supported":                      []string{"code"},
		"grant_types_supported":                         []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":              []string{"S256"},
		"token_endpoint_auth_methods_supported":         []string{"none", "client_secret_post", "client_secret_basic"},
		"introspection_endpoint":                        iss + IntrospectPath,
		"introspection_endpoint_auth_methods_supported": []string{"none", "client_secret_post", "client_secret_basic"},
		"scopes_supported":                              []string{authserver.Scope, authserver.ScopeRead},
	})
}

func (h *handler) register(w http.ResponseWriter, r *http.Request) {
	if !h.enabled(w) {
		return
	}
	var req model.ClientRegistrationRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&req); err != nil {
		writeOAuthError(w, r, &authserver.OAuthError{Status: http.StatusBadRequest, Code: "invalid_client_metadata", Description: "malformed JSON body"})
		return
	}
	res, err := h.svc.Register(r.Context(), req)
	if err != nil {
		writeOAuthError(w, r, err)
		return
	}
	noStore(w)
	writeJSON(w, http.StatusCreated, res)
}

func (h *handler) token(w http.ResponseWriter, r *http.Request) {
	if !h.enabled(w) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, r, &authserver.OAuthError{Status: http.StatusBadRequest, Code: "invalid_request", Description: "malformed form body"})
		return
	}
	// PostForm, not Form: credentials and grants must not be accepted from the
	// query string, where they would land in access logs.
	f := r.PostForm
	// A token is for one resource: refused before one of several is picked.
	if len(f["resource"]) > 1 {
		writeOAuthError(w, r, errManyResources)
		return
	}
	req := model.TokenRequest{
		GrantType: f.Get("grant_type"), Code: f.Get("code"), RedirectURI: f.Get("redirect_uri"),
		CodeVerifier: f.Get("code_verifier"), RefreshToken: f.Get("refresh_token"),
		Resource: f.Get("resource"), Scope: f.Get("scope"),
	}
	var err error
	if req.ClientID, req.ClientSecret, err = clientCredentials(r); err != nil {
		writeOAuthError(w, r, err)
		return
	}
	res, err := h.svc.Token(r.Context(), req)
	if err != nil {
		writeOAuthError(w, r, err)
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, res)
}

// clientCredentials reads client_secret_basic or client_secret_post from a
// request whose form is parsed.
func clientCredentials(r *http.Request) (id, secret string, err error) {
	id, secret, ok := r.BasicAuth()
	if !ok {
		return r.PostForm.Get("client_id"), r.PostForm.Get("client_secret"), nil
	}
	// RFC 6749 2.3.1: both parts are form-urlencoded before Basic encoding.
	id, err1 := url.QueryUnescape(id)
	secret, err2 := url.QueryUnescape(secret)
	if errors.Join(err1, err2) != nil {
		return "", "", &authserver.OAuthError{Status: http.StatusUnauthorized, Code: codeInvalidClient, Description: "malformed client credentials"}
	}
	return id, secret, nil
}

// introspect answers an app about a token its MCP server received.
func (h *handler) introspect(w http.ResponseWriter, r *http.Request) {
	if !h.enabled(w) {
		return
	}
	res, err := h.introspection(w, r)
	if err != nil {
		// Only failed client authentication meets the limiter, and only
		// afterwards: all of an app's calls come from one address, so neither
		// many at once, nor a stranger's rubbish tokens, nor another app's
		// stale secret there may cost a correct secret its answer.
		var oe *authserver.OAuthError
		if errors.As(err, &oe) && oe.Code == codeInvalidClient {
			if _, ok := h.reserve(w, r, RateScopeIntrospect); !ok {
				return
			}
		}
		writeOAuthError(w, r, err)
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, res)
}

func (h *handler) introspection(w http.ResponseWriter, r *http.Request) (model.Introspection, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	if err := r.ParseForm(); err != nil {
		return model.Introspection{}, &authserver.OAuthError{Status: http.StatusBadRequest, Code: "invalid_request", Description: "malformed form body"}
	}
	id, secret, err := clientCredentials(r)
	if err != nil {
		return model.Introspection{}, err
	}
	// PostForm only, as /oauth/token: the token must not reach access logs.
	f := r.PostForm
	if len(f["resource"]) > 1 {
		return model.Introspection{}, errManyResources
	}
	return h.svc.Introspect(r.Context(), id, secret, f.Get("token"), f.Get("resource"))
}

// reserve counts the call against the client address's budget of refused calls
// in scope, or answers 429 and returns ok=false. A caller that reserves before
// it knows the outcome, so that a burst of guesses cannot all pass, says at the
// end with done whether it refused the call; anything else is given back. Such
// calls hold a place while they run, so more of them at once than the limit are
// answered 429 even when valid.
func (h *handler) reserve(w http.ResponseWriter, r *http.Request, scope string) (done func(refused bool), ok bool) {
	ip := reqctx.ClientIP(r.Context())
	if h.limiter == nil || ip == "" {
		return func(bool) {}, true
	}
	if err := h.limiter.Reserve(scope, ip); err != nil {
		tm, limited := errs.AsTooManyRequests(err)
		if !limited {
			writeOAuthError(w, r, err)
			return nil, false
		}
		noStore(w)
		if tm.RetryAfter > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(tm.RetryAfter))
		}
		writeJSON(w, http.StatusTooManyRequests, errorBody{Error: "temporarily_unavailable"})
		return nil, false
	}
	return func(refused bool) {
		if !refused {
			h.limiter.Release(scope, ip)
		}
	}, true
}

type dataDeletionConfirmation struct {
	ID          string `json:"id"`
	UserID      string `json:"user_id"`
	Origin      string `json:"origin"`
	Reason      string `json:"reason"`
	RequestedAt string `json:"requested_at"`
}

// confirmDataDeletion answers every refusal with the same bare invalid_request,
// so a caller cannot tell an unknown token from another app's.
func (h *handler) confirmDataDeletion(w http.ResponseWriter, r *http.Request) {
	if !h.enabled(w) {
		return
	}
	done, ok := h.reserve(w, r, RateScopeAppDataDeletion)
	if !ok {
		return
	}
	refused := false
	defer func() { done(refused) }()
	invalid := func() {
		refused = true
		noStore(w)
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "invalid_request"})
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	if err := r.ParseForm(); err != nil {
		invalid()
		return
	}
	// PostForm only, as /oauth/token: the token must not reach access logs.
	c, err := h.svc.ConfirmDataDeletion(r.Context(), r.PostForm.Get("token"), r.PostForm.Get("client_id"))
	if errors.Is(err, authserver.ErrDataDeletionInvalid) {
		invalid()
		return
	}
	if err != nil {
		writeOAuthError(w, r, err)
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, dataDeletionConfirmation{
		ID: c.ID, UserID: c.UserID, Origin: c.Origin, Reason: c.Reason,
		RequestedAt: c.RequestedAt.UTC().Format(time.RFC3339),
	})
}

func (h *handler) enabled(w http.ResponseWriter) bool {
	if h.svc.Enabled() {
		return true
	}
	setCORS(w)
	writeJSON(w, http.StatusNotFound, errorBody{Error: "invalid_request", Description: "not available"})
	return false
}

type errorBody struct {
	Error       string `json:"error"`
	Description string `json:"error_description,omitempty"`
}

func writeOAuthError(w http.ResponseWriter, r *http.Request, err error) {
	noStore(w)
	var oe *authserver.OAuthError
	if !errors.As(err, &oe) {
		slog.ErrorContext(r.Context(), "oauth endpoint failed", "err", err.Error())
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "server_error"})
		return
	}
	if oe.Status == http.StatusUnauthorized && oe.Code == codeInvalidClient {
		w.Header().Set("WWW-Authenticate", `Basic realm="econumo"`)
	}
	writeJSON(w, oe.Status, errorBody{Error: oe.Code, Description: oe.Description})
}

func setCORS(w http.ResponseWriter) { w.Header().Set("Access-Control-Allow-Origin", "*") }

func noStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	setCORS(w)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}
