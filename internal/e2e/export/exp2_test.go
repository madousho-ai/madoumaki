//go:build integration

package export_test

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
)

const (
	upstreamName = "exp-upstream-Lk42"
	modelID      = "exp-model-Zq81"
	// rawMarker only occurs in the upstream's raw Jev response ({"answers":{"q1":{"type":"noul",...}}}).
	rawMarker  = `"noul"`
	rawTGError = "Bad Request: rawerr-Q9z-telegram"
	fixedUser  = "fixeduserx"

	ownerID  = int64(7000000456)
	adminID  = int64(7000000123)
	senderID = int64(7000000789)
)

// leakyGraph runs a decision, mentions the sender, the admins and a fixed user, DMs the admins,
// records, and then fails deleting the message with a raw Telegram error, so the record's trace
// holds every value an export must drop.
func leakyGraph(upID, presetID int64, instructions string) blueprint.Graph {
	return bp.Chain(bp.Message,
		bp.Decision(bp.Platform(upID, presetID), bp.YesNo("spam", instructions)),
		bp.SendMessage("警告 {{ src.sender.name }}", 0).Wire(nodes.PortMention, nodes.VarSender).
			Set("mention_admins", true).
			Set("mentions", []any{map[string]any{"id": adminID}, map[string]any{"username": fixedUser}}),
		bp.DMAdmins(nodes.DMToAdmins, "私聊文案"),
		bp.Record(),
		bp.Delete(),
	)
}

// startLeaky serves the group and enables leakyGraph on it.
func startLeaky(t *testing.T, chatID int64, title, username string) (e *env, bpID, upID, presetID int64) {
	t.Helper()
	llm := fakellm.New(t)
	llm.SetModels(fakellm.ProtocolJev, []string{modelID})
	e = start(t, testutil.AppOptions{LLM: llm},
		testutil.GroupOptions{ChatID: chatID, Title: title, Owner: ownerID, Admins: []int64{adminID}, Members: []int64{senderID}})
	if username != "" {
		e.TG.SetChatUsername(chatID, username)
	}
	e.setSettings(t, settings{})
	upID, presetID = e.PlatformUpstream(t, upstreamName, fakellm.ProtocolJev, llm.JevURL(), fakellm.Key, modelID)
	bpID = e.EnableBlueprint(t, e.Owner, e.G.ID, "leaky", leakyGraph(upID, presetID, "旧问题说明-v1"))
	return e, bpID, upID, presetID
}

// EXP-2: an unredacted export still drops upstream, model, raw response, admins, raw errors and
// non-event mentions; questions come from the version that ran.
func TestEXP2_AlwaysDroppedFields(t *testing.T) {
	t.Parallel()
	const chat = int64(-1009876543210)
	e, bpID, upID, presetID := startLeaky(t, chat, "导出群Qx", "")

	e.TG.FailNextWith("deleteMessage", chat, 1, 400, rawTGError)
	e.send(t, senderID, "加我赚钱", 1)
	e.WaitIdle(t)
	// The record itself holds every value, so their absence below is the export dropping them.
	recID := e.recordIDs(t)["加我赚钱"]
	detail := e.Owner.Get(t, testutil.GroupPath(e.G.ID, "records", strconv.FormatInt(recID, 10))).MustStatus(t, http.StatusOK)
	mustContain(t, "record detail", string(detail.Body), upstreamName, modelID, rawMarker, "rawerr-Q9z", fixedUser,
		strconv.FormatInt(adminID, 10), strconv.FormatInt(ownerID, 10))

	e.Owner.Post(t, testutil.GroupPath(e.G.ID, "blueprints", strconv.FormatInt(bpID, 10), "versions"),
		map[string]any{"base_version": 1, "graph": leakyGraph(upID, presetID, "新问题说明-v2")}).MustStatus(t, http.StatusCreated)

	var ex exportItem
	e.submit(t, e.Owner, map[string]any{}).MustStatus(t, http.StatusCreated).JSON(t, &ex)
	e.runBatch(t)
	p, _ := e.download(t, e.Owner, ex.ID)
	if len(p.lines) != 1 {
		t.Fatalf("package has %d lines, want 1", len(p.lines))
	}
	all := p.all()
	mustNotContain(t, "package", all, upstreamName, modelID, rawMarker, "rawerr-Q9z", fixedUser,
		strconv.FormatInt(adminID, 10), strconv.FormatInt(ownerID, 10), "新问题说明-v2")
	mustContain(t, "package", all, "导出群Qx", strconv.FormatInt(senderID, 10), "加我赚钱")

	steps := path(t, p.lines[0], "trace", "steps").([]any)
	kinds := []string{}
	for _, s := range steps {
		kinds = append(kinds, s.(map[string]any)["kind"].(string))
	}
	wantKinds := []string{"event_source", "decision", "send_message", "dm_admins", "record_sink", "delete_message"}
	if len(kinds) != len(wantKinds) {
		t.Fatalf("step kinds = %v, want %v", kinds, wantKinds)
	}
	for i := range wantKinds {
		if kinds[i] != wantKinds[i] {
			t.Fatalf("step kinds = %v, want %v", kinds, wantKinds)
		}
	}
	dec := steps[1].(map[string]any)["decision"].(map[string]any)
	for _, k := range []string{"llm_upstream", "model", "key_type", "response", "input_tokens", "output_tokens"} {
		if _, ok := dec[k]; ok {
			t.Errorf("decision step has %q: %v", k, dec[k])
		}
	}
	if got := path(t, dec, "questions", 0, "instructions"); got != "旧问题说明-v1" {
		t.Errorf("decision questions[0].instructions = %v, want the version that ran", got)
	}
	if got := path(t, dec, "questions", 0, "id"); got != "spam" {
		t.Errorf("decision questions[0].id = %v, want spam", got)
	}
	mentions := path(t, steps[2], "action", "mentions").([]any)
	if len(mentions) != 1 {
		t.Fatalf("send_message mentions = %v, want only the sender", mentions)
	}
	if m := mentions[0].(map[string]any); m["id"] != float64(senderID) || m["name"] != "u7000000789" {
		t.Errorf("send_message mention = %v, want {id:%d name:u7000000789}", m, senderID)
	}
	if _, ok := steps[3].(map[string]any)["action"].(map[string]any)["recipients"]; ok {
		t.Errorf("dm_admins step keeps recipients: %v", steps[3])
	}
	del := steps[5].(map[string]any)
	if del["status"] != "failed" || path(t, del, "error", "category") != "action" || path(t, del, "error", "reason") != "other" {
		t.Errorf("delete step = %v, want failed action/other", del)
	}
	if _, ok := del["action"].(map[string]any)["raw"]; ok {
		t.Errorf("delete step keeps raw: %v", del)
	}
}
