package middleware_test

import (
	"testing"

	"github.com/econumo/econumo/internal/web/middleware"
)

func TestAppAccessRoutes_ZeroValueDenies(t *testing.T) {
	if middleware.AppAccessRoutes["POST /api/v1/x/y"] != middleware.AppDenied {
		t.Fatal("an unknown route must be app-denied")
	}
	if middleware.AppDenied != 0 {
		t.Fatal("AppDenied must be the zero value")
	}
}
