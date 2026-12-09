package model_test

import (
	"reflect"
	"testing"

	"github.com/econumo/econumo/internal/model"
)

// The final call carries the code under the same rules as the confirm.
func TestScheduleUserDeletionRequest_ValidatesLikeTheConfirm(t *testing.T) {
	for _, code := range []string{"", " ", "\t"} {
		want := model.ConfirmUserDeletionRequest{Code: code}.Validate()
		got := model.ScheduleUserDeletionRequest{Code: code}.Validate()
		if want == nil || !reflect.DeepEqual(got, want) {
			t.Errorf("code %q: schedule Validate() = %#v, want the confirm's %#v", code, got, want)
		}
	}
	if err := (model.ScheduleUserDeletionRequest{Code: "123456"}).Validate(); err != nil {
		t.Errorf("a well-formed code: %v", err)
	}
}
