package onboarding

import (
	"errors"
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

// fakeIcons is one user's icons, with a write that lands between the read and
// the conditional write the first time it is asked to.
type fakeIcons struct {
	icons  map[string]string
	race   string
	reads  int
	writes int
}

func (f *fakeIcons) current() (map[string]string, error) {
	f.reads++
	out := make(map[string]string, len(f.icons))
	for k, v := range f.icons {
		out[k] = v
	}
	return out, nil
}

func (f *fakeIcons) replace(id vo.Id, from, to string) (bool, error) {
	if f.race != "" {
		f.icons[id.String()], f.race = f.race, ""
	}
	if f.icons[id.String()] != from || from == to {
		return false, nil
	}
	f.icons[id.String()] = to
	f.writes++
	return true, nil
}

func TestRepaint_TheUserPickWinsOverAnIconLandingMidWrite(t *testing.T) {
	id := vo.NewId().String()
	f := &fakeIcons{icons: map[string]string{id: "radio_button_unchecked"}, race: "home"}
	if err := repaint([]model.OnboardingIconChange{{Id: id, Icon: "restaurant"}}, f.current, f.replace); err != nil {
		t.Fatal(err)
	}
	if f.icons[id] != "restaurant" || f.reads != 2 {
		t.Fatalf("icon %q after %d reads", f.icons[id], f.reads)
	}
}

func TestRepaint_AnUnchangedIconWritesNothing(t *testing.T) {
	id := vo.NewId().String()
	f := &fakeIcons{icons: map[string]string{id: "home"}}
	if err := repaint([]model.OnboardingIconChange{{Id: id, Icon: "home"}}, f.current, f.replace); err != nil {
		t.Fatal(err)
	}
	if f.writes != 0 || f.reads != 1 {
		t.Fatalf("writes %d, reads %d", f.writes, f.reads)
	}
}

func TestRepaint_AnIDNotTheUsersIsRefused(t *testing.T) {
	f := &fakeIcons{icons: map[string]string{}}
	err := repaint([]model.OnboardingIconChange{{Id: vo.NewId().String(), Icon: "home"}}, f.current, f.replace)
	var v *errs.ValidationError
	if !errors.As(err, &v) || f.writes != 0 {
		t.Fatalf("err = %v, writes %d", err, f.writes)
	}
}
