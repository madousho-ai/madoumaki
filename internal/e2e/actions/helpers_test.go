//go:build integration

package actions

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/faketg"
)

// actionMethods are the Telegram calls an action node can make in a group.
var actionMethods = []string{"deleteMessage", "unbanChatMember", "banChatMember", "banChatSenderChat",
	"restrictChatMember", "sendMessage", "approveChatJoinRequest", "declineChatJoinRequest"}

type logItem struct {
	ID          int64   `json:"id"`
	Source      string  `json:"source"`
	BlueprintID *int64  `json:"blueprint_id"`
	NodeID      *string `json:"node_id"`
	ServiceKind *string `json:"service_kind"`
	Action      string  `json:"action"`
	Effective   *string `json:"effective"`
	Target      *struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"target"`
	MessageID   *int64  `json:"message_id"`
	Seconds     *int    `json:"seconds"`
	DeleteAfter *int    `json:"delete_after"`
	Merged      *int    `json:"merged"`
	Result      string  `json:"result"`
	Reason      *string `json:"reason"`
	Permission  bool    `json:"permission"`
	RecordID    *int64  `json:"record_id"`
}

// actionLogs returns the group's action logs, oldest first.
func actionLogs(t *testing.T, c *testutil.Client, groupID int64) []logItem {
	t.Helper()
	var page struct {
		Items []logItem `json:"items"`
		Total int64     `json:"total"`
	}
	c.Get(t, testutil.GroupPath(groupID, "action-logs")+"?limit=100").MustStatus(t, http.StatusOK).JSON(t, &page)
	out := make([]logItem, len(page.Items))
	for i, it := range page.Items {
		out[len(page.Items)-1-i] = it
	}
	return out
}

type failureItem struct {
	Source      string `json:"source"`
	BlueprintID *int64 `json:"blueprint_id"`
	Reason      string `json:"reason"`
	Count       int64  `json:"count"`
}

func actionFailures(t *testing.T, c *testutil.Client, groupID int64) []failureItem {
	t.Helper()
	var out struct {
		Items []failureItem `json:"items"`
	}
	c.Get(t, testutil.GroupPath(groupID, "action-failures")).MustStatus(t, http.StatusOK).JSON(t, &out)
	return out.Items
}

func bpPath(groupID, blueprintID int64, rest ...string) string {
	return testutil.GroupPath(groupID, append([]string{"blueprints", strconv.FormatInt(blueprintID, 10)}, rest...)...)
}

// debug keeps a temporary execution log of every run of the blueprint, not only failed ones.
func debug(t *testing.T, c *testutil.Client, groupID, blueprintID int64) {
	t.Helper()
	c.Patch(t, bpPath(groupID, blueprintID), map[string]any{"debug": true}).MustStatus(t, http.StatusOK)
}

// traces returns the blueprint's temporary execution logs, oldest first.
func traces(t *testing.T, c *testutil.Client, groupID, blueprintID int64) []records.Trace {
	t.Helper()
	var list struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	c.Get(t, bpPath(groupID, blueprintID, "traces")+"?limit=100").MustStatus(t, http.StatusOK).JSON(t, &list)
	out := make([]records.Trace, len(list.Items))
	for i, it := range list.Items {
		var tr struct {
			Trace records.Trace `json:"trace"`
		}
		c.Get(t, bpPath(groupID, blueprintID, "traces", it.ID)).MustStatus(t, http.StatusOK).JSON(t, &tr)
		out[len(list.Items)-1-i] = tr.Trace
	}
	return out
}

func step(t *testing.T, tr records.Trace, nodeID string) records.Step {
	t.Helper()
	for _, s := range tr.Main.Steps {
		if s.NodeID == nodeID {
			return s
		}
	}
	t.Fatalf("trace %s has no step %s in the main blueprint; steps %+v", tr.Task, nodeID, tr.Main.Steps)
	return records.Step{}
}

// callCounts counts each group action call the main bot made in chat.
func callCounts(tg *faketg.Server, chatID int64) map[string]int {
	out := map[string]int{}
	for _, m := range actionMethods {
		if n := len(tg.Calls(m, chatID)); n > 0 {
			out[m] = n
		}
	}
	return out
}

func memberStatus(t *testing.T, tg *faketg.Server, chatID, userID int64) string {
	t.Helper()
	g, ok := tg.Group(chatID)
	if !ok {
		t.Fatalf("no fake group %d", chatID)
	}
	m, ok := g.Members[userID]
	if !ok {
		return "left"
	}
	return string(m.Status)
}

func str(v any) string {
	if v == nil {
		return "<nil>"
	}
	return v.(string)
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func deref[T any](p *T) any {
	if p == nil {
		return nil
	}
	return *p
}
