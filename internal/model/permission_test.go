package model

import (
	"slices"
	"testing"
)

func TestParseRequestedPermissions(t *testing.T) {
	cases := []struct {
		name    string
		in      []string
		want    PermissionSet
		wantErr bool
	}{
		{name: "read", in: []string{"read"}, want: "read"},
		{name: "unsorted", in: []string{"write", "read"}, want: "read write"},
		{name: "empty", in: []string{}, wantErr: true},
		{name: "nil", in: nil, wantErr: true},
		{name: "no read", in: []string{"write"}, wantErr: true},
		{name: "users alone", in: []string{"users"}, want: "users"},
		{name: "users and optional", in: []string{"users", "notifications", "ai"}, want: "ai notifications users"},
		{name: "users next to read", in: []string{"users", "read"}, want: "read users"},
		{name: "optional alone", in: []string{"notifications"}, wantErr: true},
		{name: "write without read", in: []string{"users", "write"}, wantErr: true},
		{name: "import without read", in: []string{"users", "import"}, wantErr: true},
		{name: "repeat", in: []string{"read", "read"}, wantErr: true},
		{name: "ai", in: []string{"read", "ai"}, want: "ai read"},
		{name: "unknown", in: []string{"read", "admin"}, wantErr: true},
		{name: "case", in: []string{"read", "Read"}, wantErr: true},
		{name: "blank", in: []string{"read", ""}, wantErr: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ParseRequestedPermissions(c.in)
			if c.wantErr {
				if err == nil {
					t.Fatalf("ParseRequestedPermissions(%q) = %q, want error", c.in, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseRequestedPermissions(%q): %v", c.in, err)
			}
			if got != c.want {
				t.Fatalf("ParseRequestedPermissions(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func TestPermissionSet_Canonical(t *testing.T) {
	if NewPermissionSet(PermissionWrite, PermissionRead) != NewPermissionSet(PermissionRead, PermissionWrite) {
		t.Fatal("NewPermissionSet is order dependent")
	}
	if got := NewPermissionSet(PermissionRead, PermissionRead); got != "read" {
		t.Fatalf("NewPermissionSet dedup = %q, want %q", got, "read")
	}
	if _, err := ParsePermissionSet("write read"); err == nil {
		t.Fatal(`ParsePermissionSet("write read") accepted a non-canonical value`)
	}
	got, err := ParsePermissionSet("")
	if err != nil || got != "" {
		t.Fatalf(`ParsePermissionSet("") = %q, %v; want "", nil`, got, err)
	}
	got, err = ParsePermissionSet("notifications read")
	if err != nil || got != "notifications read" {
		t.Fatalf(`ParsePermissionSet("notifications read") = %q, %v`, got, err)
	}
	for _, bad := range []string{"read read", "admin read", " read", "read  write"} {
		if _, err := ParsePermissionSet(bad); err == nil {
			t.Fatalf("ParsePermissionSet(%q) accepted", bad)
		}
	}
}

func TestPermissionSet_RequiredOptional(t *testing.T) {
	s := PermissionSet("notifications read write")
	if got := s.Required(); got != "read write" {
		t.Fatalf("Required = %q, want %q", got, "read write")
	}
	if got := s.Optional(); got != "notifications" {
		t.Fatalf("Optional = %q, want %q", got, "notifications")
	}
	if !PermissionNotifications.Optional() || !PermissionAI.Optional() || PermissionRead.Optional() || PermissionUsers.Optional() || PermissionWrite.Optional() || PermissionImport.Optional() {
		t.Fatal("only notifications and ai are optional")
	}
	if got := NewPermissionSet(PermissionRead, PermissionAI).Optional(); got != NewPermissionSet(PermissionAI) {
		t.Fatalf("Optional = %q, want %q", got, "ai")
	}
}

func TestPermissionSet_ListOrder(t *testing.T) {
	s := PermissionSet("ai import notifications read users write")
	want := []Permission{PermissionRead, PermissionUsers, PermissionWrite, PermissionImport, PermissionNotifications, PermissionAI}
	if got := s.List(); !slices.Equal(got, want) {
		t.Fatalf("List = %v, want %v", got, want)
	}
	if got := s.Names(); !slices.Equal(got, []string{"read", "users", "write", "import", "notifications", "ai"}) {
		t.Fatalf("Names = %v", got)
	}
	if got := PermissionSet("").Names(); got == nil || len(got) != 0 {
		t.Fatalf("empty Names = %#v, want non-nil empty", got)
	}
}

func TestPermissionSet_SetOps(t *testing.T) {
	s := NewPermissionSet(PermissionRead, PermissionWrite)
	if !s.Has(PermissionRead) || s.Has(PermissionImport) {
		t.Fatal("Has")
	}
	if got := s.With(PermissionNotifications, PermissionRead); got != "notifications read write" {
		t.Fatalf("With = %q", got)
	}
	if got := s.Without(PermissionWrite, PermissionImport); got != "read" {
		t.Fatalf("Without = %q", got)
	}
	if !s.Contains("read") || !s.Contains("") || s.Contains("import read") {
		t.Fatal("Contains")
	}
	if got := PermissionSet("").With(); got != "" {
		t.Fatalf("empty With = %q", got)
	}
}

func TestNewPermissionSet_PanicsOnUnknown(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("NewPermissionSet accepted an unknown name")
		}
	}()
	NewPermissionSet(PermissionRead, "admin")
}

// Contains is a grant check: an unknown name in its argument is never
// contained, even in a set built by hand that holds the same text.
func TestPermissionSet_ContainsFailsClosed(t *testing.T) {
	if PermissionSet("admin read").Contains(PermissionSet("admin read")) {
		t.Fatal("a set with an unknown name contains itself")
	}
	if !NewPermissionSet(PermissionRead, PermissionWrite).Contains(PermissionSet("write read")) {
		t.Fatal("a known non-canonical argument is contained")
	}
	if !NewPermissionSet(PermissionRead).Contains("") {
		t.Fatal("every set contains the empty one")
	}
}
