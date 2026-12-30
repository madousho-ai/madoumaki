//go:build integration

package export_test

import (
	"net/http"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/testutil"
)

// EXP-11: without a storage backend the app starts and a submit answers 409 exports_disabled.
func TestEXP11_NoBackend(t *testing.T) {
	t.Parallel()
	e := start(t, testutil.AppOptions{NoRecordExports: true}, testutil.GroupOptions{Members: []int64{senderID}})
	e.recordAll(t)
	e.send(t, senderID, "一条", 1)
	e.submit(t, e.Owner, map[string]any{}).MustReason(t, http.StatusConflict, "exports_disabled")
	if l := e.list(t, e.Owner); l.Total != 0 {
		t.Errorf("export list total = %d, want 0", l.Total)
	}
}
