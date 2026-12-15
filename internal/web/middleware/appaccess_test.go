package middleware_test

import (
	"testing"

	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/web/middleware"
)

func TestAppAccessRoutes_ZeroValueDenies(t *testing.T) {
	if middleware.AppAccessRoutes["POST /api/v1/x/y"] != (middleware.AppRoute{}) {
		t.Fatal("an unknown route must be the zero AppRoute")
	}
	if (middleware.AppRoute{}).AppReachable() {
		t.Fatal("the zero AppRoute must be closed to apps")
	}
}

// create-tag is closed to apps but keeps its action, so a personal token's entry
// still reads "Tag: added".
func TestRouteAction(t *testing.T) {
	cases := []struct {
		method, path string
		want         activity.Action
	}{
		{"POST", "/api/v1/transaction/create-transaction", activity.Action{Subject: activity.SubjectTransaction, Verb: activity.VerbAdded, Kind: activity.KindWrite}},
		{"POST", "/api/v1/import/preview-rule", activity.Action{Subject: activity.SubjectImportRule, Verb: activity.VerbPreviewed, Kind: activity.KindRead}},
		{"GET", "/api/v1/transaction/export-transaction-list", activity.Action{Subject: activity.SubjectTransaction, Verb: activity.VerbExported, Kind: activity.KindRead}},
		{"GET", "/api/v1/account/get-account-list", activity.Action{Subject: activity.SubjectAccount, Verb: activity.VerbRead, Kind: activity.KindRead}},
		{"POST", "/api/v1/tag/create-tag", activity.Action{Subject: activity.SubjectTag, Verb: activity.VerbAdded, Kind: activity.KindWrite}},
		{"GET", "/api/v1/connection/get-connection-list", activity.Action{Subject: activity.SubjectConnection, Verb: activity.VerbRead, Kind: activity.KindRead}},
		{"GET", "/api/v1/user/get-session-list", activity.Generic(activity.KindRead)},
		{"POST", "/api/v1/user/update-password", activity.Generic(activity.KindWrite)},
		{"GET", "/api/v1/transaction/create-transaction", activity.Generic(activity.KindRead)},
		{"POST", "/api/v1/x/y", activity.Generic(activity.KindWrite)},
	}
	for _, c := range cases {
		if got := middleware.RouteAction(c.method, c.path); got != c.want {
			t.Errorf("RouteAction(%s %s) = %+v, want %+v", c.method, c.path, got, c.want)
		}
	}
}
