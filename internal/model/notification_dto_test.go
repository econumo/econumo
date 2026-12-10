package model

import (
	"errors"
	"testing"

	"github.com/econumo/econumo/internal/shared/errs"
)

func TestUpdateReminderRequest_ApplyKeepsOmitted(t *testing.T) {
	cur := NotifySettings{From: 9, To: 18, Reminder: true, ReminderHour: 12}
	if got := (UpdateReminderRequest{}).Apply(cur); got != cur {
		t.Fatalf("got %+v", got)
	}
	off, hour := false, 22
	got := UpdateReminderRequest{Reminder: &off, ReminderHour: &hour}.Apply(cur)
	if got.Reminder || got.ReminderHour != 17 {
		t.Fatalf("got %+v", got)
	}
	if got := (UpdateReminderRequest{ReminderHour: &hour}).Apply(cur); !got.Reminder {
		t.Fatalf("omitted reminder changed: %+v", got)
	}
}

func TestUpdateNotificationSettingsRequest_ApplyKeepsReminder(t *testing.T) {
	cur := NotifySettings{From: 9, To: 22, Reminder: true, ReminderHour: 21}
	got := UpdateNotificationSettingsRequest{From: 9, To: 18, LowBalance: true}.Apply(cur)
	if !got.Reminder || got.ReminderHour != 17 || got.To != 18 || !got.LowBalance || got.Inbox {
		t.Fatalf("got %+v", got)
	}
}

func TestUpdateReminderRequest_ValidateReminderHour(t *testing.T) {
	for _, h := range []int{4, 23} {
		err := (UpdateReminderRequest{ReminderHour: &h}).Validate()
		var v *errs.ValidationError
		if !errors.As(err, &v) || len(v.Fields) != 1 || v.Fields[0].Key != "reminderHour" || v.Fields[0].Code != errs.CodeOutOfRange {
			t.Fatalf("hour %d: %v", h, err)
		}
	}
	for _, h := range []int{5, 22} {
		if err := (UpdateReminderRequest{ReminderHour: &h}).Validate(); err != nil {
			t.Fatalf("hour %d: %v", h, err)
		}
	}
	if err := (UpdateReminderRequest{}).Validate(); err != nil {
		t.Fatal(err)
	}
}
