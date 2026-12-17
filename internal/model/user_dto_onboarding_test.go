package model_test

import (
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
)

func TestUpdateOnboardingRequestValidate(t *testing.T) {
	str := func(s string) *string { return &s }
	cases := []struct {
		name     string
		value    *string
		wantCode string
	}{
		{"nil", nil, errs.CodeIsBlank},
		{"empty", str(""), errs.CodeIsBlank},
		{"started", str("started"), ""},
		{"completed", str("completed"), errs.CodeInvalidChoice},
		{"mixed", str("plan,!import"), ""},
		{"all", str("import,categories,!accounts,plan,!apple_wallet"), ""},
		{"connect", str("import,categories,accounts,plan,!connect"), ""},
		{"apps", str("categories,accounts,plan,apps,!connect"), ""},
		{"apps skipped", str("categories,!apps"), ""},
		{"duplicate", str("plan,plan"), errs.CodeInvalidChoice},
		{"duplicate skipped", str("plan,!plan"), errs.CodeInvalidChoice},
		{"unknown", str("foo"), errs.CodeInvalidChoice},
		{"started in list", str("started,plan"), errs.CodeInvalidChoice},
		{"empty item", str("plan,"), errs.CodeInvalidChoice},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := model.UpdateOnboardingRequest{Value: tc.value}.Validate()
			if tc.wantCode == "" {
				if err != nil {
					t.Fatalf("Validate() = %v, want nil", err)
				}
				return
			}
			verr, ok := errs.AsValidation(err)
			if !ok || len(verr.Fields) != 1 || verr.Fields[0].Key != "value" || verr.Fields[0].Code != tc.wantCode {
				t.Fatalf("Validate() = %v, want value/%s", err, tc.wantCode)
			}
		})
	}
}

func TestUpdateOnboardingRequestValidate_Notifications(t *testing.T) {
	for value, ok := range map[string]bool{
		"notifications":                true,
		"!notifications":               true,
		"categories,~notifications":    true,
		"~plan":                        false,
		"notifications,~notifications": false,
		"~~notifications":              false,
		"!~notifications":              false,
		"home_screen":                  false,
	} {
		err := model.UpdateOnboardingRequest{Value: &value}.Validate()
		if (err == nil) != ok {
			t.Errorf("Validate(%q) = %v, want ok=%v", value, err, ok)
		}
	}
}

func TestCompleteOnboardingRequestValidate(t *testing.T) {
	if err := (model.CompleteOnboardingRequest{}).Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestOnboardingSetNotificationsStepRequestValidate(t *testing.T) {
	for state, ok := range map[string]bool{"handoff": true, "skipped": true, "done": true, "": false, "pending": false} {
		err := model.OnboardingSetNotificationsStepRequest{State: state}.Validate()
		if (err == nil) != ok {
			t.Errorf("Validate(%q) = %v, want ok=%v", state, err, ok)
		}
	}
}

func TestOnboardingFinishImportRequestValidate(t *testing.T) {
	good := model.OnboardingFinishImportRequest{AccountIds: []string{"019a0000-0000-7000-8000-000000000001"}}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (model.OnboardingFinishImportRequest{}).Validate(); err != nil {
		t.Fatal(err)
	}
	bad := model.OnboardingFinishImportRequest{AccountIds: []string{"019a0000-0000-7000-8000-000000000001", "nope"}}
	verr, ok := errs.AsValidation(bad.Validate())
	if !ok || len(verr.Fields) != 1 || verr.Fields[0].Key != "accountIds" {
		t.Fatalf("Validate() = %v", bad.Validate())
	}
}
