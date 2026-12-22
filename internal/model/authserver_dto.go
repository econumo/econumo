package model

import (
	"strings"

	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

type ClientRegistrationRequest struct {
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
}

type ClientRegistrationResult struct {
	ClientID                string   `json:"client_id"`
	ClientIDIssuedAt        int64    `json:"client_id_issued_at"`
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	ClientSecret            string   `json:"client_secret,omitempty"`
	ClientSecretExpiresAt   *int64   `json:"client_secret_expires_at,omitempty"`
}

// AuthorizationRequest is the consent page's view of /oauth/authorize's query
// (the SPA forwards the OAuth parameters under these camelCase names).
type AuthorizationRequest struct {
	ClientID            string `json:"clientId"`
	RedirectURI         string `json:"redirectUri"`
	ResponseType        string `json:"responseType"`
	CodeChallenge       string `json:"codeChallenge"`
	CodeChallengeMethod string `json:"codeChallengeMethod"`
	Resource            string `json:"resource"`
	Scope               string `json:"scope"`
	State               string `json:"state"`
	// AppApproval is the approval the consent page was shown for the app the
	// resource names, sent back by approve-authorization.
	AppApproval string `json:"appApproval"`
}

// Validate is a no-op: protocol validation lives in the service, where a bad
// request must be told apart as redirectable or not.
func (r AuthorizationRequest) Validate() error { return nil }

type AuthorizationRequestResult struct {
	ClientName       string `json:"clientName"`
	RedirectHost     string `json:"redirectHost"`
	IsLoopback       bool   `json:"isLoopback"`
	IsGlobal         bool   `json:"isGlobal"`
	Scope            string `json:"scope"`            // "mcp" | "read" | "app_mcp"
	ErrorRedirectURL string `json:"errorRedirectUrl"` // non-empty: navigate there instead of showing consent
	// The app the assistant asks to use; "" and empty for Econumo itself.
	AppName string `json:"appName"`
	AppID   string `json:"appId"`
	// AppHost is where an app the user installed by address comes from; "" for
	// an official app.
	AppHost string `json:"appHost"`
	// AppPermissions is what the user granted the app, AppApproval that approval;
	// both are empty while AppReady is false.
	AppPermissions []string `json:"appPermissions"`
	AppApproval    string   `json:"appApproval"`
	// AppReady is false when the user must open the app in Econumo before an
	// assistant can be connected to it.
	AppReady bool `json:"appReady"`
}

type AuthorizationDecisionResult struct {
	RedirectURL string `json:"redirectUrl"`
}

type TokenRequest struct {
	GrantType, Code, RedirectURI, CodeVerifier, RefreshToken, Resource, Scope, ClientID, ClientSecret string
}

type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
}

// Introspection is the RFC 7662 answer about one token: everything but Active
// is set only when it is true.
type Introspection struct {
	Active    bool   `json:"active"`
	Scope     string `json:"scope,omitempty"`
	TokenType string `json:"token_type,omitempty"`
	ClientID  string `json:"client_id,omitempty"`
	Subject   string `json:"sub,omitempty"`
	Audience  string `json:"aud,omitempty"`
	Issuer    string `json:"iss,omitempty"`
	ExpiresAt int64  `json:"exp,omitempty"` // Unix seconds
}

type ConnectedAppResult struct {
	ID           string `json:"id"`
	ClientName   string `json:"clientName"`
	RedirectHost string `json:"redirectHost"`
	IsLoopback   bool   `json:"isLoopback"`
	IsGlobal     bool   `json:"isGlobal"`
	CreatedAt    string `json:"createdAt"`
	LastUsedAt   string `json:"lastUsedAt"`
	ClientID     string `json:"clientId"`
	IsEmbeddable bool   `json:"isEmbeddable"`
	// DeletesData: uninstalling asks the app to delete the user's data.
	DeletesData bool `json:"deletesData"`
	// ResourceName is the app an assistant is connected to, "" for Econumo
	// itself. Such a connection is never IsEmbeddable, even when the assistant
	// has become an app: revoking it ends that connection only.
	ResourceName string `json:"resourceName"`
}

type RevokeConnectedAppRequest struct {
	ID string `json:"id"`
}

func (r RevokeConnectedAppRequest) Validate() error {
	if strings.TrimSpace(r.ID) == "" {
		return errs.NewValidation("Validation failed",
			errs.FieldError{Key: "id", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	if _, err := vo.ParseId(r.ID); err != nil {
		return errs.NewValidation("Validation failed",
			errs.FieldError{Key: "id", Message: "This value is not a valid UUID.", Code: errs.CodeInvalidUUID})
	}
	return nil
}
