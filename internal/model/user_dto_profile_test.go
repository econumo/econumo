package model_test

import (
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
)

type validator interface{ Validate() error }

func TestProfileRequestsValidate(t *testing.T) {
	long := strings.Repeat("p", model.PasswordMaxLen+1)
	cases := []struct {
		name       string
		req        validator
		wantFields map[string]string
	}{
		{"create without password", model.CreateProfileRequest{Name: "Anna", Email: "anna@example.test"}, nil},
		{"create with password", model.CreateProfileRequest{Name: "Anna", Email: "anna@example.test", Password: "secretpass"}, nil},
		{"create short password", model.CreateProfileRequest{Name: "Anna", Email: "anna@example.test", Password: "short"}, map[string]string{"password": errs.CodeTooShort}},
		{"create long password", model.CreateProfileRequest{Name: "Anna", Email: "anna@example.test", Password: long}, map[string]string{"password": errs.CodeTooLong}},
		{"create blank", model.CreateProfileRequest{}, map[string]string{"email": errs.CodeIsBlank, "name": errs.CodeIsBlank}},
		{"create bad email short name", model.CreateProfileRequest{Name: "An", Email: "anna"}, map[string]string{"email": errs.CodeInvalidEmail, "name": errs.CodeTooShort}},
		{"open", model.OpenProfileRequest{ID: "0190f2c4-0000-7000-8000-000000000001"}, nil},
		{"open blank id", model.OpenProfileRequest{Password: "x"}, map[string]string{"id": errs.CodeIsBlank}},
		{"set", model.SetPasswordRequest{Password: "secretpass"}, nil},
		{"set blank", model.SetPasswordRequest{}, map[string]string{"password": errs.CodeIsBlank}},
		{"set short", model.SetPasswordRequest{Password: "short"}, map[string]string{"password": errs.CodeTooShort}},
		{"remove", model.RemovePasswordRequest{Password: "x"}, nil},
		{"remove blank", model.RemovePasswordRequest{}, map[string]string{"password": errs.CodeIsBlank}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.req.Validate()
			if tc.wantFields == nil {
				if err != nil {
					t.Fatalf("Validate() = %v, want nil", err)
				}
				return
			}
			verr, ok := errs.AsValidation(err)
			if !ok {
				t.Fatalf("Validate() = %v, want *ValidationError", err)
			}
			if len(verr.Fields) != len(tc.wantFields) {
				t.Fatalf("got %d field errors %v, want %d", len(verr.Fields), verr.Fields, len(tc.wantFields))
			}
			for _, f := range verr.Fields {
				if code, ok := tc.wantFields[f.Key]; !ok || f.Code != code {
					t.Errorf("unexpected field error %+v", f)
				}
			}
		})
	}
}
