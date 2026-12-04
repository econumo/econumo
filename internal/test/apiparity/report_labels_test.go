package apiparity

import (
	"bytes"
	"net/http"
	"testing"

	"github.com/econumo/econumo/internal/test/dbtest"
)

func TestEmptyReportLabelsPreserveWireResponse(t *testing.T) {
	h := NewHarness(t, dbtest.New(t))
	token := h.Token(t, OwnerID, OwnerEmail)
	for _, scope := range []string{"", "&budgetId=" + Budget} {
		for _, step := range []string{"", "&step=month"} {
			path := "/api/v1/report/get-flow-report?from=2024-04-01&to=2024-04-01" + scope + step
			status, original := h.Call(t, http.MethodGet, path, token, nil)
			filteredStatus, empty := h.Call(t, http.MethodGet, path+"&labelIds=", token, nil)
			if status != http.StatusOK || filteredStatus != status || !bytes.Equal(original, empty) {
				t.Fatalf("empty label selection changed %s: %d %s vs %d %s", path, status, original, filteredStatus, empty)
			}
		}
	}
}
