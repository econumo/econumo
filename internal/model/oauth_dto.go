package model

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/econumo/econumo/internal/shared/errs"
)

type ProviderItem struct {
	Id   string `json:"id"`
	Name string `json:"name"`
}

// StartOAuthRequest's return fields are raw JSON because only the desktop
// client reads them: a web client sending them with any JSON type must decode
// and validate exactly as before they existed, like any unknown field.
type StartOAuthRequest struct {
	Provider    string          `json:"provider"`
	Client      string          `json:"client"`
	ReturnPort  json.RawMessage `json:"returnPort,omitempty" swaggertype:"integer"`
	ReturnNonce json.RawMessage `json:"returnNonce,omitempty" swaggertype:"string"`
}

var returnNonceRe = regexp.MustCompile(`^[A-Za-z0-9_-]{16,128}$`)

// Port is the desktop app's loopback port, 0 for any other client or when
// the value is not an integer.
func (r StartOAuthRequest) Port() int {
	var port int
	if r.Client != OAuthClientDesktop || json.Unmarshal(r.ReturnPort, &port) != nil {
		return 0
	}
	return port
}

// Nonce is the desktop app's per-attempt nonce, "" for any other client or
// when the value is not a string.
func (r StartOAuthRequest) Nonce() string {
	var nonce string
	if r.Client != OAuthClientDesktop || json.Unmarshal(r.ReturnNonce, &nonce) != nil {
		return ""
	}
	return nonce
}

func (r StartOAuthRequest) Validate() error {
	var fields []errs.FieldError
	if !IsOAuthProvider(r.Provider) {
		fields = append(fields, errs.FieldError{Key: "provider", Message: "The value you selected is not a valid choice.", Code: errs.CodeInvalidChoice})
	}
	switch r.Client {
	case OAuthClientWeb:
	case OAuthClientDesktop:
		if p := r.Port(); p < 1024 || p > 65535 {
			fields = append(fields, errs.FieldError{Key: "returnPort", Message: "The value you selected is not a valid choice.", Code: errs.CodeInvalidChoice})
		}
		if !returnNonceRe.MatchString(r.Nonce()) {
			fields = append(fields, errs.FieldError{Key: "returnNonce", Message: "The value you selected is not a valid choice.", Code: errs.CodeInvalidChoice})
		}
	default:
		fields = append(fields, errs.FieldError{Key: "client", Message: "The value you selected is not a valid choice.", Code: errs.CodeInvalidChoice})
	}
	if len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

type StartOAuthResult struct {
	Url string `json:"url"`
	// Flow is the one-flow secret the client stores and presents at
	// exchange-handoff; it never leaves the client that started the flow.
	Flow string `json:"flow"`
}

type ExchangeHandoffRequest struct {
	Code string `json:"code"`
	Flow string `json:"flow"`
}

func (r ExchangeHandoffRequest) Validate() error {
	var fields []errs.FieldError
	if strings.TrimSpace(r.Code) == "" {
		fields = append(fields, errs.FieldError{Key: "code", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	if strings.TrimSpace(r.Flow) == "" {
		fields = append(fields, errs.FieldError{Key: "flow", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	if len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

// CompleteLinkRequest redeems the link handoff the callback parked. Both
// halves are required: the code proves the provider answered, the flow secret
// proves this client started the link.
type CompleteLinkRequest struct {
	Code string `json:"code"`
	Flow string `json:"flow"`
}

func (r CompleteLinkRequest) Validate() error {
	var fields []errs.FieldError
	if strings.TrimSpace(r.Code) == "" {
		fields = append(fields, errs.FieldError{Key: "code", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	if strings.TrimSpace(r.Flow) == "" {
		fields = append(fields, errs.FieldError{Key: "flow", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	if len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

type CompleteLinkResult struct {
	Provider string `json:"provider"`
}

type IdentityItem struct {
	Provider  string `json:"provider"`
	Email     string `json:"email"`
	CreatedAt string `json:"createdAt"`
}

type UnlinkIdentityRequest struct {
	Provider string `json:"provider"`
}

func (r UnlinkIdentityRequest) Validate() error {
	if !IsOAuthProvider(r.Provider) {
		return errs.NewValidation("Validation failed", errs.FieldError{Key: "provider", Message: "The value you selected is not a valid choice.", Code: errs.CodeInvalidChoice})
	}
	return nil
}

type UnlinkIdentityResult struct{}
