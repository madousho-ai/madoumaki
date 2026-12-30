//go:build integration

package export_test

import (
	"mime"
	"net/http"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/testutil"
)

func downloadName(t *testing.T, r *testutil.Resp) string {
	t.Helper()
	_, params, err := mime.ParseMediaType(r.Header.Get("Content-Disposition"))
	if err != nil {
		t.Fatalf("Content-Disposition %q: %v", r.Header.Get("Content-Disposition"), err)
	}
	return params["filename"]
}

// EXP-3: redaction ["group"] removes the group's title, username and chat ID from the package and
// the file name, and keeps the sender. filter.labels in the manifest is not asserted (§16).
func TestEXP3_GroupRedaction(t *testing.T) {
	t.Parallel()
	const chat = int64(-1009876543211)
	clk := testutil.NewClock()
	e := start(t, testutil.AppOptions{Clock: clk},
		testutil.GroupOptions{ChatID: chat, Title: "导出群Rk", Owner: ownerID, Members: []int64{senderID}})
	e.TG.SetChatUsername(chat, "expgrouprk")
	e.setSettings(t, settings{})
	e.recordAll(t)
	e.send(t, senderID, "欢迎来导出群Rk https://t.me/c/9876543211/5 @expgrouprk", 1)

	clk.Set(time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC))
	var redacted, plain exportItem
	e.submit(t, e.Owner, map[string]any{"redaction": []string{"group"}}).MustStatus(t, http.StatusCreated).JSON(t, &redacted)
	e.submit(t, e.Owner, map[string]any{}).MustStatus(t, http.StatusCreated).JSON(t, &plain)
	e.runBatch(t)

	p, r := e.download(t, e.Owner, redacted.ID)
	if got := downloadName(t, r); got != "执行记录-2026-12-22.zip" {
		t.Errorf("redacted file name = %q, want 执行记录-2026-12-22.zip", got)
	}
	all := p.all()
	mustNotContain(t, "redacted package", all, "导出群Rk", "expgrouprk", "9876543211")
	mustContain(t, "redacted package", all, "u7000000789", "7000000789")
	if got := path(t, p.lines[0], "trace", "snapshot", "message", "text"); got != "欢迎来group_1 https://t.me/c/1/5 @group_1" {
		t.Errorf("redacted text = %v", got)
	}
	if got := path(t, p.lines[0], "trace", "snapshot", "chat"); got.(map[string]any)["id"] != float64(1) || got.(map[string]any)["title"] != "group_1" || got.(map[string]any)["username"] != "group_1" {
		t.Errorf("redacted chat = %v, want id 1, title and username group_1", got)
	}
	if got := path(t, p.manifest, "group"); got.(map[string]any)["id"] != float64(1) || got.(map[string]any)["title"] != "group_1" || got.(map[string]any)["username"] != nil {
		t.Errorf("redacted manifest group = %v, want {id:1 title:group_1 username:null}", got)
	}
	if got := path(t, p.lines[0], "trace", "snapshot", "message", "from", "name"); got != "u7000000789" {
		t.Errorf("sender name = %v, want kept", got)
	}

	pp, pr := e.download(t, e.Owner, plain.ID)
	if got := downloadName(t, pr); got != "导出群Rk-执行记录-2026-12-22.zip" {
		t.Errorf("unredacted file name = %q, want 导出群Rk-执行记录-2026-12-22.zip", got)
	}
	mustContain(t, "unredacted package", pp.all(), "导出群Rk", "expgrouprk", "9876543211")
}
