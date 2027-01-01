//go:build integration

package examples_test

import (
	"net/http"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
)

// The keys and node IDs the import dialog would draw at random, fixed here so the answers can be written out.
var (
	newKeys = map[string]string{"autospam": "kauto001", "report": "krep0001", "markspam": "kmark001", "whitelist": "kwl00001"}
	newIDs  = map[string]string{"cmds": "n1cmds", "c_wl": "n2cwl0", "c_mark": "n3mark", "c_rep": "n4rep0", "c_auto": "n5auto"}
)

// importAntispamFacts imports the shipped example into f's fresh group the way a user does and commits it.
func (f *fixture) importAntispamFacts(t *testing.T) {
	t.Helper()
	w := f.importFragment(t, readBundle(t, antispamFacts), newKeys, newIDs, "cmds")
	f.Owner.Post(t, f.path("blueprint-commits"), commitReq{workspace: w, Message: "导入"}).MustStatus(t, http.StatusCreated)
}

type fileFacts struct {
	Format  string
	Version int
	ID      string
	Kind    string
	Event   string
	Keys    []string
}

// The example downloaded from the docs site passes the import dialog's file gate, its import preview in a
// fresh group, the editor's check and the commit, with no errors. The bundle format and version are the
// code's current ones, not literals: the dialog refuses a file of any other version, so a version bump
// without a new example must fail here.
func TestTheAntispamFactsExampleImportsIntoAFreshGroup(t *testing.T) {
	t.Parallel()
	f := start(t)
	b := readBundle(t, antispamFacts)
	event := "<no fragment event>"
	if b.Fragment != nil && b.Fragment.Event != nil {
		event = *b.Fragment.Event
	}
	keys := []string{}
	for _, s := range b.Blueprints {
		keys = append(keys, s.Key)
	}
	testutil.Eq(t, "file", fileFacts{b.Format, b.Version, b.ID, b.Kind, event, keys}, fileFacts{
		Format: blueprint.BundleFormat, Version: blueprint.BundleVersion, ID: "antispam-facts-v1", Kind: "fragment", Event: "message",
		Keys: []string{"autospam", "report", "markspam", "whitelist"},
	})

	testutil.Eq(t, "import preview", testutil.Do[previewAnswer](t, f.Owner, http.MethodPost, f.path("blueprint-import-preview"), previewBody(t, b), http.StatusOK),
		previewAnswer{KVCollisions: []string{}, Imported: []importedItem{}})

	// A fresh group is granted no enrichment and no stored images, and the platform upstreams take no
	// images: the check says so, and the commit turns those switches off instead of refusing.
	enrichOff := []problem{
		{Location: "nodes/start/config/enrich/references", Code: "grant_off", Param: "references"},
		{Location: "nodes/start/config/enrich/public_pages", Code: "grant_off", Param: "public_pages"},
		{Location: "nodes/start/config/enrich/images", Code: "grant_off", Param: "images"},
		{Location: "nodes/start/config/enrich/personal_channel", Code: "grant_off", Param: "personal_channel"},
		{Location: "nodes/rec/config/image_storage", Code: "grant_off", Param: "image_storage"},
	}
	noImages := func(node string) problem {
		return problem{Location: "nodes/" + node + "/config/llm_upstream", Code: "images_not_allowed"}
	}
	// The reply is only checked for nil by a condition, which the check does not narrow by.
	markspamNil := []problem{{Location: "nodes/del/inputs/message", Code: "maybe_nil"}}
	recStorageOff := problem{Location: "nodes/rec/config/image_storage", Code: "grant_off", Param: "image_storage"}
	reportNil := []problem{{Location: "nodes/d1/inputs/material", Code: "maybe_nil"}, {Location: "nodes/del/inputs/message", Code: "maybe_nil"}}
	hamStorageOff := problem{Location: "nodes/rec_ham/config/image_storage", Code: "grant_off", Param: "image_storage"}

	w := f.importFragment(t, b, newKeys, newIDs, "cmds")
	check := testutil.Do[checkAnswer](t, f.Owner, http.MethodPost, f.path("blueprint-check"), w, http.StatusOK)
	testutil.Eq(t, "check", check, checkAnswer{Blueprints: map[string]issues{
		"main":     {Errors: []problem{}, Warnings: []problem{}},
		"kauto001": {Errors: []problem{}, Warnings: append(append([]problem{}, enrichOff...), noImages("d1"), noImages("d2"), noImages("d3"))},
		"krep0001": {Errors: []problem{}, Warnings: append(append(append([]problem{}, reportNil...), enrichOff...), hamStorageOff, noImages("d1"))},
		"kmark001": {Errors: []problem{}, Warnings: append(append([]problem{}, markspamNil...), recStorageOff)},
		"kwl00001": {Errors: []problem{}, Warnings: []problem{}},
	}})

	c := testutil.Do[commitAnswer](t, f.Owner, http.MethodPost, f.path("blueprint-commits"), commitReq{workspace: w, Message: "导入"}, http.StatusCreated)
	offs := []turnedOff{{"start", "references"}, {"start", "public_pages"}, {"start", "images"}, {"start", "personal_channel"}, {"rec", "image_storage"}}
	testutil.Eq(t, "commit", commitView{Committed: c.Commit != nil, TurnedOff: c.TurnedOff, Issues: c.Issues}, commitView{
		Committed: true,
		TurnedOff: map[string][]turnedOff{"kauto001": offs, "krep0001": append(append([]turnedOff{}, offs...), turnedOff{"rec_ham", "image_storage"}), "kmark001": {{"rec", "image_storage"}}},
		Issues: map[string]issues{
			"main":     {Errors: []problem{}, Warnings: []problem{}},
			"kauto001": {Errors: []problem{}, Warnings: []problem{}},
			"krep0001": {Errors: []problem{}, Warnings: reportNil},
			"kmark001": {Errors: []problem{}, Warnings: markspamNil},
			"kwl00001": {Errors: []problem{}, Warnings: []problem{}},
		},
	})

	gid := f.Group.ID
	testutil.Eq(t, "import preview after the commit", testutil.Do[previewAnswer](t, f.Owner, http.MethodPost, f.path("blueprint-import-preview"), previewBody(t, b), http.StatusOK),
		previewAnswer{KVCollisions: []string{}, Imported: []importedItem{
			{BundleKey: "autospam", ID: bp.BlueprintID(t, f, gid, "kauto001"), Key: "kauto001", Name: "检测广告"},
			{BundleKey: "markspam", ID: bp.BlueprintID(t, f, gid, "kmark001"), Key: "kmark001", Name: "标记广告"},
			{BundleKey: "report", ID: bp.BlueprintID(t, f, gid, "krep0001"), Key: "krep0001", Name: "举报广告"},
			{BundleKey: "whitelist", ID: bp.BlueprintID(t, f, gid, "kwl00001"), Key: "kwl00001", Name: "广告白名单"},
		}})
}

type commitView struct {
	Committed bool
	TurnedOff map[string][]turnedOff
	Issues    map[string]issues
}

// jevAnswer is a Jev answer to the two yes/no questions of a decision node, in the node's question order.
func jevAnswer(q1, q2 string) fakellm.Step {
	return fakellm.Step{Body: `{"model":"jev-latest","answers":{"q1":{"type":"noul","noul":` + q1 + `},"q2":{"type":"noul","noul":` + q2 + `}}}`}
}

type judged struct {
	Records     int
	MessageLeft bool
	Labels      []string
	Answers     []records.AnswerSummary
	JevCalls    int
	OpenAICalls int
}

// A member's black-market ad that Jev scores as promoting (F2 0.95) and illicit (F3 0.97, at or over the
// 0.9 threshold) is deleted and recorded as spam, illicit, without asking the LLM to review it.
func TestTheAntispamFactsExampleDeletesAnAdScoredIllicit(t *testing.T) {
	t.Parallel()
	f := start(t)
	f.importAntispamFacts(t)
	f.LLM.Script(jevAnswer("0.95", "0.3"), jevAnswer("0.97", "0.05"))

	msg := f.say(memberID, "出售银行卡 跑分 收U 私聊")
	f.WaitRecords(t, f.Group.ID, 1, waitFor)
	f.Settle(t)
	rs := f.WaitRecords(t, f.Group.ID, 1, waitFor)
	rec := f.record(t, rs[0].ID)
	testutil.Eq(t, "judged", judged{
		Records: len(rs), MessageLeft: f.TG.HasMessage(f.Group.ChatID, msg), Labels: rec.Labels, Answers: rec.Summary.Answers,
		JevCalls: f.LLM.Count("/jev/v1/systemone"), OpenAICalls: f.LLM.Count("/openai/v1/chat/completions"),
	}, judged{
		Records: 1, MessageLeft: false, Labels: []string{"spam", "illicit"},
		Answers: []records.AnswerSummary{
			{Node: "JEV：在不在推（F2 F1）", Question: "f1", Answer: "no", Probability: new(0.3)},
			{Node: "JEV：在不在推（F2 F1）", Question: "f2", Answer: "yes", Probability: new(0.95)},
			{Node: "JEV：推的是什么（F3 F4）", Question: "f3", Answer: "yes", Probability: new(0.97)},
			{Node: "JEV：推的是什么（F3 F4）", Question: "f4", Answer: "no", Probability: new(0.05)},
		},
		JevCalls: 2, OpenAICalls: 0,
	})
}

// An admin's message is not judged: the same ad from an admin stays, asks no upstream and leaves no
// record. Control: the member's copy sent after it is judged and deleted.
func TestTheAntispamFactsExampleDoesNotJudgeAnAdmin(t *testing.T) {
	t.Parallel()
	f := start(t)
	f.importAntispamFacts(t)
	f.LLM.Script(jevAnswer("0.95", "0.3"), jevAnswer("0.97", "0.05"))

	fromAdmin := f.say(adminID, "出售银行卡 跑分 收U 私聊")
	fromMember := f.say(memberID, "出售银行卡 跑分 收U 私聊")
	f.WaitRecords(t, f.Group.ID, 1, waitFor)
	f.Settle(t)
	type outcome struct {
		AdminsLeft, MembersLeft bool
		Records                 int
		JevCalls                int
	}
	testutil.Eq(t, "outcome", outcome{
		AdminsLeft: f.TG.HasMessage(f.Group.ChatID, fromAdmin), MembersLeft: f.TG.HasMessage(f.Group.ChatID, fromMember),
		Records: len(f.WaitRecords(t, f.Group.ID, 1, waitFor)), JevCalls: f.LLM.Count("/jev/v1/systemone"),
	}, outcome{AdminsLeft: true, MembersLeft: false, Records: 1, JevCalls: 2})
}
