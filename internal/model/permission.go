package model

import (
	"fmt"
	"slices"
	"strings"
)

// Permission is one name in an embedded app's permission list.
type Permission string

const (
	PermissionRead          Permission = "read"
	PermissionUsers         Permission = "users"
	PermissionWrite         Permission = "write"
	PermissionImport        Permission = "import"
	PermissionNotifications Permission = "notifications"
	PermissionAI            Permission = "ai"
)

// AppPermissionNames is every known name, in display order.
var AppPermissionNames = []Permission{PermissionRead, PermissionUsers, PermissionWrite, PermissionImport, PermissionNotifications, PermissionAI}

// Optional reports whether the user may decline the permission and still install the app.
func (p Permission) Optional() bool {
	return p == PermissionNotifications || p == PermissionAI
}

func (p Permission) known() bool {
	return slices.Contains(AppPermissionNames, p)
}

// PermissionSet is canonical: known names, sorted, space-joined; "" is empty.
// The canonical form makes two sets comparable with == and storable as one column.
type PermissionSet string

// NewPermissionSet sorts and dedups; it panics on an unknown name, which is a programming error.
func NewPermissionSet(names ...Permission) PermissionSet {
	out := make([]string, 0, len(names))
	for _, p := range names {
		if !p.known() {
			panic(fmt.Sprintf("model: unknown permission %q", p))
		}
		out = append(out, string(p))
	}
	slices.Sort(out)
	return PermissionSet(strings.Join(slices.Compact(out), " "))
}

// ParsePermissionSet reads a stored column and rejects anything that is not already canonical.
func ParsePermissionSet(stored string) (PermissionSet, error) {
	if stored == "" {
		return "", nil
	}
	parts := strings.Split(stored, " ")
	names := make([]Permission, 0, len(parts))
	for _, part := range parts {
		p := Permission(part)
		if !p.known() {
			return "", fmt.Errorf("unknown permission %q", part)
		}
		names = append(names, p)
	}
	set := NewPermissionSet(names...)
	if string(set) != stored {
		return "", fmt.Errorf("permission set %q is not canonical", stored)
	}
	return set, nil
}

// ParseRequestedPermissions reads a manifest or request list: known names, no
// repeats, read or users present, and read next to write or import, whose
// answers carry the user's data.
func ParseRequestedPermissions(names []string) (PermissionSet, error) {
	if len(names) == 0 {
		return "", fmt.Errorf("permissions must not be empty")
	}
	seen := make([]Permission, 0, len(names))
	for _, name := range names {
		p := Permission(name)
		if !p.known() {
			return "", fmt.Errorf("unknown permission %q", name)
		}
		if slices.Contains(seen, p) {
			return "", fmt.Errorf("permission %q is repeated", name)
		}
		seen = append(seen, p)
	}
	if !slices.Contains(seen, PermissionRead) {
		for _, p := range []Permission{PermissionWrite, PermissionImport} {
			if slices.Contains(seen, p) {
				return "", fmt.Errorf("permission %q needs %q", p, PermissionRead)
			}
		}
		if !slices.Contains(seen, PermissionUsers) {
			return "", fmt.Errorf("permissions must include %q or %q", PermissionRead, PermissionUsers)
		}
	}
	return NewPermissionSet(seen...), nil
}

func (s PermissionSet) Has(p Permission) bool {
	return slices.Contains(strings.Fields(string(s)), string(p))
}

// List returns the set in AppPermissionNames order.
func (s PermissionSet) List() []Permission {
	out := make([]Permission, 0, len(AppPermissionNames))
	for _, p := range AppPermissionNames {
		if s.Has(p) {
			out = append(out, p)
		}
	}
	return out
}

// Names returns List as strings; never nil, so it encodes as a JSON array.
func (s PermissionSet) Names() []string {
	list := s.List()
	out := make([]string, len(list))
	for i, p := range list {
		out[i] = string(p)
	}
	return out
}

func (s PermissionSet) Required() PermissionSet {
	return s.filter(func(p Permission) bool { return !p.Optional() })
}

func (s PermissionSet) Optional() PermissionSet {
	return s.filter(Permission.Optional)
}

// Contains is a grant check, so it fails closed: a name in o that is not known
// is never contained, even when s holds the same text.
func (s PermissionSet) Contains(o PermissionSet) bool {
	for _, name := range strings.Fields(string(o)) {
		p := Permission(name)
		if !p.known() || !s.Has(p) {
			return false
		}
	}
	return true
}

func (s PermissionSet) With(p ...Permission) PermissionSet {
	return NewPermissionSet(append(s.List(), p...)...)
}

func (s PermissionSet) Without(p ...Permission) PermissionSet {
	return s.filter(func(q Permission) bool { return !slices.Contains(p, q) })
}

func (s PermissionSet) filter(keep func(Permission) bool) PermissionSet {
	var out []Permission
	for _, p := range s.List() {
		if keep(p) {
			out = append(out, p)
		}
	}
	return NewPermissionSet(out...)
}
