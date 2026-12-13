package user

import (
	"strings"

	"github.com/econumo/econumo/internal/model"
)

// ExcludeList is the addresses the inactivity pass never marks. An entry with
// `*` is a pattern where each `*` matches any run of characters; everything
// else is literal and the pattern must cover the whole address.
type ExcludeList struct {
	exact    map[string]bool
	patterns []string
}

func NewExcludeList(entries []string) ExcludeList {
	var l ExcludeList
	for _, e := range entries {
		e = model.NormalizeEmail(e)
		switch {
		case e == "":
		case strings.Contains(e, "*"):
			l.patterns = append(l.patterns, e)
		default:
			if l.exact == nil {
				l.exact = make(map[string]bool)
			}
			l.exact[e] = true
		}
	}
	return l
}

func (l ExcludeList) Matches(email string) bool {
	email = model.NormalizeEmail(email)
	if email == "" {
		return false
	}
	if l.exact[email] {
		return true
	}
	for _, p := range l.patterns {
		if matchWildcard(p, email) {
			return true
		}
	}
	return false
}

// matchWildcard is linear: the prefix and suffix are anchored first so they
// never overlap, then each middle piece takes its leftmost occurrence, which
// is always safe when `*` is the only wildcard.
func matchWildcard(pattern, s string) bool {
	pieces := strings.Split(pattern, "*")
	if len(pieces) == 1 {
		return pattern == s
	}
	first, last := pieces[0], pieces[len(pieces)-1]
	if !strings.HasPrefix(s, first) {
		return false
	}
	s = s[len(first):]
	if !strings.HasSuffix(s, last) {
		return false
	}
	s = s[:len(s)-len(last)]
	for _, piece := range pieces[1 : len(pieces)-1] {
		i := strings.Index(s, piece)
		if i < 0 {
			return false
		}
		s = s[i+len(piece):]
	}
	return true
}
