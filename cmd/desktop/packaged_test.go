package main

import (
	"errors"
	"testing"
)

const testLocalAppData = `C:\Users\u\AppData\Local`

func TestPackagedDataBase(t *testing.T) {
	want := `C:\Users\u\AppData\Local\Packages\Econumo.App_abc\LocalState`
	if got := packagedDataBase(testLocalAppData, "Econumo.App_abc"); got != want {
		t.Fatalf("packagedDataBase = %q, want %q", got, want)
	}
}

func TestPackagedAliasPath(t *testing.T) {
	want := `C:\Users\u\AppData\Local\Microsoft\WindowsApps\Econumo.App_abc\econumo.exe`
	if got := packagedAliasPath(testLocalAppData, "Econumo.App_abc"); got != want {
		t.Fatalf("packagedAliasPath = %q, want %q", got, want)
	}
}

func TestWindowClassFor(t *testing.T) {
	cases := map[string]string{
		"msstore": "EconumoStoreWindow",
		"direct":  "EconumoWindow",
		"":        "EconumoWindow",
		"mas":     "EconumoWindow",
	}
	for channel, want := range cases {
		if got := windowClassFor(channel); got != want {
			t.Errorf("windowClassFor(%q) = %q, want %q", channel, got, want)
		}
	}
}

func TestResolveStoreBase_NonStoreChannelsKeepTodaysPath(t *testing.T) {
	for _, channel := range []string{"direct", "", "mas"} {
		called := false
		family := func() (string, error) { called = true; return "Econumo.App_abc", nil }
		base, store, err := resolveStoreBase(channel, family, testLocalAppData)
		if err != nil || store || base != "" || called {
			t.Errorf("channel %q: base %q, store %v, err %v, family called %v", channel, base, store, err, called)
		}
	}
}

func TestResolveStoreBase_MSStoreUsesThePackageFolder(t *testing.T) {
	base, store, err := resolveStoreBase("msstore", func() (string, error) { return "Econumo.App_abc", nil }, testLocalAppData)
	if err != nil || !store {
		t.Fatalf("store %v, err %v", store, err)
	}
	if want := packagedDataBase(testLocalAppData, "Econumo.App_abc"); base != want {
		t.Fatalf("base %q, want %q", base, want)
	}
}

// A Store build that cannot find its package must stop: falling back would
// open the direct install's %LOCALAPPDATA%\Econumo.
func TestResolveStoreBase_MSStoreWithoutAPackageFails(t *testing.T) {
	failing := func() (string, error) { return "", errNoPackage }
	if base, _, err := resolveStoreBase("msstore", failing, testLocalAppData); err == nil || base != "" {
		t.Errorf("failed lookup: base %q, err %v", base, err)
	} else if !errors.Is(err, errNoPackage) {
		t.Errorf("failed lookup: err %v does not wrap errNoPackage", err)
	}
	empty := func() (string, error) { return "", nil }
	if base, _, err := resolveStoreBase("msstore", empty, testLocalAppData); err == nil || base != "" {
		t.Errorf("empty family: base %q, err %v", base, err)
	}
	ok := func() (string, error) { return "Econumo.App_abc", nil }
	if base, _, err := resolveStoreBase("msstore", ok, ""); err == nil || base != "" {
		t.Errorf("empty LOCALAPPDATA: base %q, err %v", base, err)
	}
}
