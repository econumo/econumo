package model_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

func fieldKeys(err error) []string {
	v, ok := errs.AsValidation(err)
	if !ok {
		return nil
	}
	keys := make([]string, 0, len(v.Fields))
	for _, f := range v.Fields {
		keys = append(keys, f.Key)
	}
	return keys
}

func TestCreateRecurringTransactionRequest_Validate(t *testing.T) {
	err := model.CreateRecurringTransactionRequest{}.Validate()
	keys := strings.Join(fieldKeys(err), ",")
	if strings.Contains(","+keys+",", ",id,") {
		t.Fatalf("create has no id to validate: %q", keys)
	}
	for _, want := range []string{"type", "amount", "accountId", "schedule", "nextPaymentAt"} {
		if !strings.Contains(keys, want) {
			t.Fatalf("missing field error %q in %q", want, keys)
		}
	}

	ok := model.CreateRecurringTransactionRequest{
		Type: "expense", Amount: vo.NewFlexString("50"),
		AccountId: "0197b7e0-0000-7000-8000-000000000002",
		Schedule:  "monthly", NextPaymentAt: "2026-08-01 00:00:00",
	}
	if err := ok.Validate(); err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}

	bad := ok
	bad.NextPaymentAt = "2026-08-01"
	badErr := bad.Validate()
	if badErr == nil {
		t.Fatal("date without time must be rejected")
	}
	v, isValidation := errs.AsValidation(badErr)
	if !isValidation {
		t.Fatalf("expected ValidationError, got %T", badErr)
	}
	found := false
	for _, f := range v.Fields {
		if f.Key == "nextPaymentAt" {
			found = true
			if f.Message != "This value is not a valid datetime." {
				t.Fatalf("nextPaymentAt message = %q, want %q", f.Message, "This value is not a valid datetime.")
			}
		}
	}
	if !found {
		t.Fatal("missing nextPaymentAt field error for bad datetime")
	}
}

func TestPostRecurringTransactionRequest_Validate(t *testing.T) {
	err := model.PostRecurringTransactionRequest{}.Validate()
	keys := strings.Join(fieldKeys(err), ",")
	if strings.Contains(","+keys+",", ",id,") {
		t.Fatalf("post has no id to validate: %q", keys)
	}
	for _, want := range []string{"recurringId", "type", "amount", "accountId", "date"} {
		if !strings.Contains(keys, want) {
			t.Fatalf("missing field error %q in %q", want, keys)
		}
	}
}

func TestUpdateRequest_EndsAtChange(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		wantSet bool
		wantVal string
		wantErr bool
	}{
		{"absent", `{}`, false, "", false},
		{"null", `{"endsAt":null}`, true, "", false},
		{"empty", `{"endsAt":""}`, true, "", false},
		{"valid", `{"endsAt":"2027-03-15 00:00:00"}`, true, "2027-03-15 00:00:00", false},
		{"malformed", `{"endsAt":"15.03.2027"}`, false, "", true},
		{"not a string", `{"endsAt":5}`, false, "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var req model.UpdateRecurringTransactionRequest
			if err := json.Unmarshal([]byte(c.body), &req); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			set, val, err := req.EndsAtChange()
			if c.wantErr {
				if err == nil {
					t.Fatalf("want error, got set=%v val=%v", set, val)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if set != c.wantSet {
				t.Fatalf("set = %v, want %v", set, c.wantSet)
			}
			got := ""
			if val != nil {
				got = val.Format(datetime.Layout)
			}
			if got != c.wantVal {
				t.Fatalf("value = %q, want %q", got, c.wantVal)
			}
		})
	}
}

func TestRecurringRequests_ValidateEndsAt(t *testing.T) {
	base := func() model.CreateRecurringTransactionRequest {
		return model.CreateRecurringTransactionRequest{
			Type: "expense", Amount: vo.NewFlexString("50"),
			AccountId: "0197b7e0-0000-7000-8000-000000000002",
			Schedule:  "monthly", NextPaymentAt: "2026-08-01 00:00:00",
		}
	}
	bad := "2027-13-01"
	c := base()
	c.EndsAt = &bad
	if keys := strings.Join(fieldKeys(c.Validate()), ","); keys != "endsAt" {
		t.Fatalf("create: field errors %q, want endsAt", keys)
	}
	empty := ""
	c.EndsAt = &empty
	if err := c.Validate(); err != nil {
		t.Fatalf("create: empty endsAt rejected: %v", err)
	}

	for _, raw := range []string{`"2027-13-01"`, `5`} {
		u := model.UpdateRecurringTransactionRequest{
			Id: "0197b7e0-0000-7000-8000-000000000001", Type: "expense", Amount: vo.NewFlexString("50"),
			AccountId: "0197b7e0-0000-7000-8000-000000000002",
			Schedule:  "monthly", NextPaymentAt: "2026-08-01 00:00:00",
			EndsAt: json.RawMessage(raw),
		}
		err := u.Validate()
		v, ok := errs.AsValidation(err)
		if !ok || len(v.Fields) != 1 || v.Fields[0].Key != "endsAt" || v.Fields[0].Code != errs.CodeInvalidFormat {
			t.Fatalf("update %s: got %v", raw, err)
		}
	}
}

func TestRecurringRequests_ExpectedNextPaymentAtIsCanonical(t *testing.T) {
	for _, tc := range []struct {
		value string
		ok    bool
	}{
		{"2026-08-31 00:00:00", true},
		{"2026-08-31 00:00:00.000", false},
		{"2026-08-31 00:00:00.5", false},
		{"2026-08-31", false},
		{"2026-08-31T00:00:00", false},
	} {
		v := tc.value
		skip := model.SkipRecurringTransactionRequest{Id: "0197b7e0-0000-7000-8000-000000000001", ExpectedNextPaymentAt: &v}.Validate()
		post := model.PostRecurringTransactionRequest{ExpectedNextPaymentAt: &v}.Validate()
		for name, err := range map[string]error{"skip": skip, "post": post} {
			has := strings.Contains(","+strings.Join(fieldKeys(err), ",")+",", ",expectedNextPaymentAt,")
			if has == tc.ok {
				t.Errorf("%s %q: expectedNextPaymentAt error = %v, want %v", name, v, has, !tc.ok)
			}
		}
	}
}
