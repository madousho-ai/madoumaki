//go:build integration

package export_test

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

// EXP-5: admins export only while the owner delegates it; another group's export ID answers the same
// 404 as an ID that does not exist.
func TestEXP5_DelegationAndCrossGroup(t *testing.T) {
	t.Parallel()
	e := start(t, testutil.AppOptions{}, testutil.GroupOptions{Owner: ownerID, Admins: []int64{adminID}, Members: []int64{senderID}})
	e.setSettings(t, settings{})
	e.recordAll(t)
	e.send(t, senderID, "一条", 1)
	admin := e.Login(t, adminID)
	gid := e.G.ID

	var ready, queued exportItem
	e.submit(t, e.Owner, map[string]any{}).MustStatus(t, http.StatusCreated).JSON(t, &ready)
	e.runBatch(t)
	e.submit(t, e.Owner, map[string]any{}).MustStatus(t, http.StatusCreated).JSON(t, &queued)
	rid, qid := strconv.FormatInt(ready.ID, 10), strconv.FormatInt(queued.ID, 10)
	query := map[string]any{"limit": map[string]any{"mode": "all"}}

	forbidden := func(t *testing.T, c *testutil.Client) {
		t.Helper()
		c.Post(t, exportsPath(gid, "preview"), query).MustStatus(t, http.StatusForbidden)
		c.Post(t, exportsPath(gid), query).MustStatus(t, http.StatusForbidden)
		c.Get(t, exportsPath(gid)).MustStatus(t, http.StatusForbidden)
		c.Get(t, exportsPath(gid, rid, "download")).MustStatus(t, http.StatusForbidden)
		c.Post(t, exportsPath(gid, qid, "cancel"), nil).MustStatus(t, http.StatusForbidden)
		c.Delete(t, exportsPath(gid, rid)).MustStatus(t, http.StatusForbidden)
	}
	forbidden(t, admin)
	if got := e.item(t, e.Owner, queued.ID).Status; got != "queued" {
		t.Fatalf("queued export is %s after the admin's refused cancel", got)
	}

	e.Owner.Put(t, testutil.GroupPath(gid, "record-export-delegation"), map[string]any{"enabled": true}).MustStatus(t, http.StatusOK)
	var pv struct {
		Matched    int64 `json:"matched"`
		WillExport int64 `json:"will_export"`
	}
	admin.Post(t, exportsPath(gid, "preview"), query).MustStatus(t, http.StatusOK).JSON(t, &pv)
	if pv.Matched != 1 || pv.WillExport != 1 {
		t.Errorf("admin preview = %+v, want matched 1, will_export 1", pv)
	}
	if n := len(e.list(t, admin).Items); n != 2 {
		t.Errorf("admin list has %d exports, want 2", n)
	}
	e.download(t, admin, ready.ID)
	admin.Post(t, exportsPath(gid, qid, "cancel"), nil).MustStatus(t, http.StatusNoContent)
	admin.Post(t, exportsPath(gid), query).MustStatus(t, http.StatusCreated)
	admin.Delete(t, exportsPath(gid, rid)).MustStatus(t, http.StatusNoContent)
	admin.Put(t, testutil.GroupPath(gid, "record-export-delegation"), map[string]any{"enabled": false}).MustStatus(t, http.StatusForbidden)

	e.Owner.Put(t, testutil.GroupPath(gid, "record-export-delegation"), map[string]any{"enabled": false}).MustStatus(t, http.StatusOK)
	forbidden(t, admin)

	b := e.ServeGroup(t, testutil.GroupOptions{Owner: ownerID, Members: []int64{senderID}})
	bp.CommitMain(t, e, b.ID, e.Owner.TelegramID, chainRecord())
	e.TG.PushGroupText(b.ChatID, senderID, "乙群")
	e.WaitRecords(t, b.ID, 1, recordWait)
	var other exportItem
	e.Owner.Post(t, exportsPath(b.ID), query).MustStatus(t, http.StatusCreated).JSON(t, &other)
	e.runBatch(t)
	e.Owner.Get(t, exportsPath(b.ID, strconv.FormatInt(other.ID, 10), "download")).MustStatus(t, http.StatusOK)

	const missing = "999999"
	oid := strconv.FormatInt(other.ID, 10)
	for _, c := range []struct {
		name          string
		cross, absent func() *testutil.Resp
	}{
		{"download", func() *testutil.Resp { return e.Owner.Get(t, exportsPath(gid, oid, "download")) },
			func() *testutil.Resp { return e.Owner.Get(t, exportsPath(gid, missing, "download")) }},
		{"cancel", func() *testutil.Resp { return e.Owner.Post(t, exportsPath(gid, oid, "cancel"), nil) },
			func() *testutil.Resp { return e.Owner.Post(t, exportsPath(gid, missing, "cancel"), nil) }},
		{"delete", func() *testutil.Resp { return e.Owner.Delete(t, exportsPath(gid, oid)) },
			func() *testutil.Resp { return e.Owner.Delete(t, exportsPath(gid, missing)) }},
	} {
		x, y := c.cross(), c.absent()
		x.MustStatus(t, http.StatusNotFound)
		if x.Reason != y.Reason || string(x.Body) != string(y.Body) {
			t.Errorf("%s: other group's export answers %q %s, a missing one %q %s", c.name, x.Reason, x.Body, y.Reason, y.Body)
		}
	}
	e.Owner.Get(t, exportsPath(b.ID, oid, "download")).MustStatus(t, http.StatusOK)
}
