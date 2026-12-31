//go:build integration

package material

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/material"
	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
)

// Material enrichment per frame (contracts/execution.md §6, research R25): the main blueprint's frame
// uses the event source's settings, a sub blueprint's frame its start node's; what was looked up is
// shared by the whole execution, whether a frame may use it is decided per frame.

const (
	refText = "找我 @spam_ch"
	// Decisions here read only the message block, so the material is the message's segments and no
	// sender lookup happens.
	matWithRef    = `{"message":[{"type":"text","text":"找我 "},{"type":"mention","text":"@spam_ch",` + spamProfile + `}]}`
	matWithoutRef = `{"message":[{"type":"text","text":"找我 "},{"type":"mention","text":"@spam_ch"}]}`

	pcChat     = int64(-1009000000021)
	pcUsername = "pc_ch"
	pcTitle    = "个人频道"
)

var (
	enrichNone       = records.Enrichment{References: records.EnrichmentOff, PublicPages: records.EnrichmentOff, Images: records.EnrichmentOff, PersonalChannel: records.EnrichmentOff}
	enrichReferences = records.Enrichment{References: records.EnrichmentOn, PublicPages: records.EnrichmentOff, Images: records.EnrichmentOff, PersonalChannel: records.EnrichmentOff}
	enrichRefsDenied = records.Enrichment{References: records.EnrichmentNotGranted, PublicPages: records.EnrichmentOff, Images: records.EnrichmentOff, PersonalChannel: records.EnrichmentOff}
	enrichChannel    = records.Enrichment{References: records.EnrichmentOff, PublicPages: records.EnrichmentOff, Images: records.EnrichmentOff, PersonalChannel: records.EnrichmentOn}

	spamChUse = records.ProfileUse{Kind: "reference", Target: "spam_ch", Source: records.SourceFetched, Status: records.StatusOK}
)

func (f *fixture) messageDecision() bp.Node {
	return f.decision().Set("blocks", []string{material.BlockMessage})
}

// callFrame is the frame the call node nodeID of the main blueprint ran, after checking how the call ended.
func callFrame(t *testing.T, tr records.Trace, nodeID, end string) records.Frame {
	t.Helper()
	st := step(t, tr, nodeID)
	if st.Call == nil || st.Call.Frame == nil {
		t.Fatalf("call step %s has no frame: %+v", nodeID, st)
	}
	if st.Call.End != end {
		t.Fatalf("call step %s ended %q, want %q", nodeID, st.Call.End, end)
	}
	return *st.Call.Frame
}

func frameStep(t *testing.T, fr records.Frame, nodeID string) records.Step {
	t.Helper()
	for _, s := range fr.Steps {
		if s.NodeID == nodeID {
			return s
		}
	}
	t.Fatalf("frame %s has no step for node %s: %+v", fr.Blueprint.Key, nodeID, fr.Steps)
	return records.Step{}
}

func frameEnrich(t *testing.T, what string, fr records.Frame, want records.Enrichment) {
	t.Helper()
	if fr.Enrich == nil {
		t.Fatalf("%s: frame %s records no enrichment", what, fr.Blueprint.Key)
	}
	testutil.Eq(t, what+" enrichment", *fr.Enrich, want)
}

func decisionMaterial(t *testing.T, what string, st records.Step, want string) {
	t.Helper()
	if st.Decision == nil {
		t.Fatalf("%s: step %s is no decision: %+v", what, st.NodeID, st)
	}
	var b bytes.Buffer
	if err := json.Compact(&b, st.Decision.Material); err != nil {
		t.Fatalf("%s: material %s: %v", what, st.Decision.Material, err)
	}
	if b.String() != want {
		t.Fatalf("%s: material\n got %s\nwant %s", what, b.String(), want)
	}
}

func conditionStep(t *testing.T, what string, st records.Step, result bool, reads []records.Read) {
	t.Helper()
	if st.Condition == nil || st.Condition.Result == nil {
		t.Fatalf("%s: step %s has no condition result: %+v", what, st.NodeID, st)
	}
	if *st.Condition.Result != result {
		t.Fatalf("%s: %s is %v, want %v", what, st.Condition.Expr, *st.Condition.Result, result)
	}
	testutil.Eq(t, what+" reads", st.Condition.Reads, reads)
}

// profileUses lists the trace's lookups of kind without their fetch time, which follows the real clock.
func profileUses(tr records.Trace, kind string) []records.ProfileUse {
	out := []records.ProfileUse{}
	for _, u := range tr.Profiles {
		if u.Kind == kind {
			u.FetchedAt = time.Time{}
			out = append(out, u)
		}
	}
	return out
}

func frameBlueprint(t *testing.T, fr records.Frame, c bp.Committed, key string) {
	t.Helper()
	testutil.Eq(t, "frame blueprint", fr.Blueprint, records.FrameBlueprint{ID: c.Blueprints[key], Key: key, Name: key, Version: 1})
}

// E20: the main blueprint's source has references on and its decision gets the profile; the sub
// blueprint's start node has them off, so its decision gets no profile although the execution already
// looked the channel up.
func TestE20_SubWithoutReferencesGetsNoReferenceBlock(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	f.channel(spamChat, "spam_ch", spamTitle, spamDesc)
	f.setGrants(t, grantSet{References: true})
	c := bp.Commit(t, f, bp.Set{Group: f.g.ID, By: f.owner.TelegramID,
		Main: bp.ChainFrom(bp.MessageSource().Enrich(nodes.EnrichReferences), f.messageDecision(), bp.Call("ad"), bp.Record()),
		Subs: []bp.Blueprint{bp.Sub("ad", bp.Message).Chain(f.messageDecision())},
	})

	f.pushText(refText)
	tr := f.record(t, 1).Trace
	if tr.Outcome != records.OutcomeOK {
		t.Fatalf("outcome %s, want ok", tr.Outcome)
	}
	frameEnrich(t, "main", tr.Main, enrichReferences)
	decisionMaterial(t, "main d1", step(t, tr, "d1"), matWithRef)

	sub := callFrame(t, tr, "call1", records.CallReturned)
	frameBlueprint(t, sub, c, "ad")
	frameEnrich(t, "sub", sub, enrichNone)
	decisionMaterial(t, "sub d1", frameStep(t, sub, "d1"), matWithoutRef)

	if n := len(f.decisionBodies()); n != 2 {
		t.Fatalf("%d decision requests, want 2", n)
	}
	if n := f.usernameLookups("spam_ch"); n != 1 {
		t.Fatalf("getChat @spam_ch %d times, want 1", n)
	}
	testutil.Eq(t, "reference lookups", profileUses(tr, "reference"), []records.ProfileUse{spamChUse})
}

// The reverse of E20: the start node has references on and the event source off, so only the sub
// blueprint's decision gets the profile. Its material comes in through a message plain input.
func TestSubWithReferencesMainWithout(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	f.channel(spamChat, "spam_ch", spamTitle, spamDesc)
	f.setGrants(t, grantSet{References: true})
	c := bp.Commit(t, f, bp.Set{Group: f.g.ID, By: f.owner.TelegramID,
		Main: bp.Chain(bp.Message, f.messageDecision(), bp.Call("ad").Input("i_m", "evt.message"), bp.Record()),
		Subs: []bp.Blueprint{bp.Sub("ad", bp.Message, bp.PlainInput("m", bp.TypeMessage).Required()).
			Enrich(nodes.EnrichReferences).
			Chain(f.messageDecision().Input(nodes.PortMaterial, "input.m"))},
	})

	f.pushText(refText)
	tr := f.record(t, 1).Trace
	if tr.Outcome != records.OutcomeOK {
		t.Fatalf("outcome %s, want ok", tr.Outcome)
	}
	frameEnrich(t, "main", tr.Main, enrichNone)
	decisionMaterial(t, "main d1", step(t, tr, "d1"), matWithoutRef)

	sub := callFrame(t, tr, "call1", records.CallReturned)
	frameBlueprint(t, sub, c, "ad")
	frameEnrich(t, "sub", sub, enrichReferences)
	decisionMaterial(t, "sub d1", frameStep(t, sub, "d1"), matWithRef)

	if n := f.usernameLookups("spam_ch"); n != 1 {
		t.Fatalf("getChat @spam_ch %d times, want 1", n)
	}
	testutil.Eq(t, "reference lookups", profileUses(tr, "reference"), []records.ProfileUse{spamChUse})
}

// What one frame looked up is shared: the main blueprint and two calls of the same sub blueprint all
// with references on look the channel up once.
func TestLookupSharedAcrossFrames(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	f.channel(spamChat, "spam_ch", spamTitle, spamDesc)
	f.setGrants(t, grantSet{References: true})
	bp.Commit(t, f, bp.Set{Group: f.g.ID, By: f.owner.TelegramID,
		Main: bp.ChainFrom(bp.MessageSource().Enrich(nodes.EnrichReferences), f.messageDecision(), bp.Call("ad"), bp.Call("ad"), bp.Record()),
		Subs: []bp.Blueprint{bp.Sub("ad", bp.Message).Enrich(nodes.EnrichReferences).Chain(f.messageDecision())},
	})

	f.pushText(refText)
	tr := f.record(t, 1).Trace
	if tr.Outcome != records.OutcomeOK {
		t.Fatalf("outcome %s, want ok", tr.Outcome)
	}
	decisionMaterial(t, "main d1", step(t, tr, "d1"), matWithRef)
	for _, call := range []string{"call1", "call2"} {
		sub := callFrame(t, tr, call, records.CallReturned)
		frameEnrich(t, call, sub, enrichReferences)
		decisionMaterial(t, call+" d1", frameStep(t, sub, "d1"), matWithRef)
	}
	if n := len(f.decisionBodies()); n != 3 {
		t.Fatalf("%d decision requests, want 3", n)
	}
	if n := f.usernameLookups("spam_ch"); n != 1 {
		t.Fatalf("getChat @spam_ch %d times, want 1", n)
	}
	testutil.Eq(t, "reference lookups", profileUses(tr, "reference"), []records.ProfileUse{spamChUse})
}

// The lookup budget is the execution's, not a frame's (research R8: a call starts no task and resets no
// budget): with one lookup per task, the main blueprint spends it on @ch_aaa, and the sub blueprint,
// with references on as well, gets @ch_aaa from what the execution looked up and finds @ch_bbb over
// budget instead of looking it up.
func TestLookupBudgetSharedAcrossFrames(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	f.channel(-1009000000011, "ch_aaa", "频道甲", "甲")
	f.channel(-1009000000012, "ch_bbb", "频道乙", "乙")
	f.Root(t).Put(t, "/api/root/lookup-budget", map[string]int{"lookups": 1, "window_seconds": 10}).MustStatus(t, http.StatusOK)
	f.setGrants(t, grantSet{References: true})
	bp.Commit(t, f, bp.Set{Group: f.g.ID, By: f.owner.TelegramID,
		Main: bp.ChainFrom(bp.MessageSource().Enrich(nodes.EnrichReferences), f.messageDecision(), bp.Call("ad"), bp.Record()),
		Subs: []bp.Blueprint{bp.Sub("ad", bp.Message).Enrich(nodes.EnrichReferences).Chain(f.messageDecision())},
	})

	f.pushText("看 @ch_aaa 和 @ch_bbb")
	tr := f.record(t, 1).Trace
	if tr.Outcome != records.OutcomeOK {
		t.Fatalf("outcome %s, want ok", tr.Outcome)
	}
	// "profile":null marks a mention that could not be looked up; with references off the key is absent.
	const mat = `{"message":[{"type":"text","text":"看 "},` +
		`{"type":"mention","text":"@ch_aaa","profile":{"kind":"channel","name":"频道甲","description":"甲"}},` +
		`{"type":"text","text":" 和 "},{"type":"mention","text":"@ch_bbb","profile":null}]}`
	decisionMaterial(t, "main d1", step(t, tr, "d1"), mat)
	sub := callFrame(t, tr, "call1", records.CallReturned)
	frameEnrich(t, "sub", sub, enrichReferences)
	decisionMaterial(t, "sub d1", frameStep(t, sub, "d1"), mat)
	if n := f.allUsernameLookups(); n != 1 {
		t.Fatalf("%d username lookups, want 1", n)
	}
	testutil.Eq(t, "reference lookups", profileUses(tr, "reference"), []records.ProfileUse{
		{Kind: "reference", Target: "ch_aaa", Source: records.SourceFetched, Status: records.StatusOK},
		{Kind: "reference", Target: "ch_bbb", Status: records.StatusOverBudget},
	})
}

// A participant passed as a plain input does not carry the personal channel the main blueprint looked
// up: a sub blueprint with personal channels off reads none, one with them on reads it from the
// execution's lookup without asking Telegram again.
func TestParticipantInputCarriesNoLookups(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	f.channel(pcChat, pcUsername, pcTitle, "我的频道")
	f.TG.SetPersonalChat(memberID, models.Chat{ID: pcChat, Type: models.ChatTypeChannel, Title: pcTitle, Username: pcUsername})
	f.TG.SetMemberCount(pcChat, 321)
	f.setGrants(t, grantSet{PersonalChannel: true})
	p := bp.PlainInput("p", bp.TypeParticipant).Required()
	isNil := bp.Condition("input.p.personal_channel == nil")
	bp.Commit(t, f, bp.Set{Group: f.g.ID, By: f.owner.TelegramID,
		Main: bp.ChainFrom(bp.MessageSource().Enrich(nodes.EnrichPersonalChannel),
			bp.Condition("evt.sender.personal_channel != nil"),
			bp.Call("off").Input("i_p", "evt.sender"),
			bp.Call("on").Input("i_p", "evt.sender"),
			bp.Record()),
		Subs: []bp.Blueprint{
			bp.Sub("off", bp.Message, p).Chain(isNil),
			bp.Sub("on", bp.Message, p).Enrich(nodes.EnrichPersonalChannel).Chain(isNil),
		},
	})

	f.pushText("你好")
	tr := f.record(t, 1).Trace
	if tr.Outcome != records.OutcomeOK {
		t.Fatalf("outcome %s, want ok", tr.Outcome)
	}
	frameEnrich(t, "main", tr.Main, enrichChannel)
	conditionStep(t, "main c1", step(t, tr, "c1"), true, []records.Read{{Path: "evt.sender.personal_channel"}})

	off := callFrame(t, tr, "call1", records.CallReturned)
	frameEnrich(t, "off", off, enrichNone)
	conditionStep(t, "off c1", frameStep(t, off, "c1"), true,
		[]records.Read{{Path: "input.p.personal_channel", Nil: true, NilAt: "input.p.personal_channel"}})

	on := callFrame(t, tr, "call2", records.CallReturned)
	frameEnrich(t, "on", on, enrichChannel)
	conditionStep(t, "on c1", frameStep(t, on, "c1"), false, []records.Read{{Path: "input.p.personal_channel"}})

	if n := len(f.TG.Calls("getChatMemberCount", pcChat)); n != 1 {
		t.Fatalf("getChatMemberCount of the personal channel %d times, want 1", n)
	}
	testutil.Eq(t, "personal channel lookups", profileUses(tr, "personal_channel"), []records.ProfileUse{
		{Kind: "personal_channel", Target: "42:-1009000000021", Source: records.SourceFetched, Status: records.StatusOK},
	})
}

// The Root grant caps a start node's enrichment at execution time: committed while granted, revoked
// afterwards, the sub blueprint's references are not_granted and nothing is looked up; granted again,
// they are on.
func TestStartNodeEnrichmentCappedByGrant(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	f.channel(spamChat, "spam_ch", spamTitle, spamDesc)
	f.setGrants(t, grantSet{References: true})
	bp.Commit(t, f, bp.Set{Group: f.g.ID, By: f.owner.TelegramID,
		Main: bp.Chain(bp.Message, bp.Call("ad"), bp.Record()),
		Subs: []bp.Blueprint{bp.Sub("ad", bp.Message).Enrich(nodes.EnrichReferences).Chain(f.messageDecision())},
	})
	f.setGrants(t, grantSet{})

	f.pushText(refText)
	tr := f.record(t, 1).Trace
	if tr.Outcome != records.OutcomeOK {
		t.Fatalf("outcome %s, want ok", tr.Outcome)
	}
	frameEnrich(t, "main", tr.Main, enrichNone)
	sub := callFrame(t, tr, "call1", records.CallReturned)
	frameEnrich(t, "sub without the grant", sub, enrichRefsDenied)
	decisionMaterial(t, "sub d1 without the grant", frameStep(t, sub, "d1"), matWithoutRef)
	if n := f.usernameLookups("spam_ch"); n != 0 {
		t.Fatalf("getChat @spam_ch %d times without the grant, want 0", n)
	}
	testutil.Eq(t, "reference lookups without the grant", profileUses(tr, "reference"), []records.ProfileUse{})

	f.setGrants(t, grantSet{References: true})
	f.pushText(refText)
	tr = f.record(t, 2).Trace
	sub = callFrame(t, tr, "call1", records.CallReturned)
	frameEnrich(t, "sub with the grant", sub, enrichReferences)
	decisionMaterial(t, "sub d1 with the grant", frameStep(t, sub, "d1"), matWithRef)
	if n := f.usernameLookups("spam_ch"); n != 1 {
		t.Fatalf("getChat @spam_ch %d times with the grant, want 1", n)
	}
}

// A commit turns off a start node's enrichment switches the group is not granted, the same way as an
// event source's, and reports them under the sub blueprint's key; a granted switch stays on.
func TestCommitTurnsOffUngrantedStartNodeSwitches(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	f.setGrants(t, grantSet{References: true})
	main := bp.Chain(bp.Message, bp.Call("ad"))
	sub := bp.Sub("ad", bp.Message).
		Enrich(nodes.EnrichReferences, nodes.EnrichPublicPages, nodes.EnrichImages, nodes.EnrichPersonalChannel).
		Chain(bp.AddLabels("seen"))

	var created commitResp
	f.owner.Post(t, testutil.GroupPath(f.g.ID, "blueprint-commits"), bp.HeadBody(t, f, f.g.ID).WithMain(main).WithSub(sub).WithMessage("")).
		MustStatus(t, http.StatusCreated).JSON(t, &created)
	testutil.Eq(t, "turned_off", created.TurnedOff, map[string][]turnedOff{
		"ad": {{"start", "public_pages"}, {"start", "images"}, {"start", "personal_channel"}},
	})
	if created.Commit == nil {
		t.Fatal("the commit wrote no commit")
	}

	var got struct {
		Blueprints []struct {
			Key   string `json:"key"`
			Graph struct {
				Nodes []struct {
					ID     string          `json:"id"`
					Config json.RawMessage `json:"config"`
				} `json:"nodes"`
			} `json:"graph"`
		} `json:"blueprints"`
	}
	f.owner.Get(t, testutil.GroupPath(f.g.ID, "blueprint-commits", itoa(created.Commit.ID))).MustStatus(t, http.StatusOK).JSON(t, &got)
	var enrich map[string]any
	found := 0
	for _, b := range got.Blueprints {
		for _, n := range b.Graph.Nodes {
			if b.Key != "ad" || n.ID != bp.StartID {
				continue
			}
			found++
			var c struct {
				Enrich map[string]any `json:"enrich"`
			}
			if err := json.Unmarshal(n.Config, &c); err != nil {
				t.Fatal(err)
			}
			enrich = c.Enrich
		}
	}
	if found != 1 {
		t.Fatalf("commit %d has %d start nodes in sub blueprint ad, want 1: %+v", created.Commit.ID, found, got.Blueprints)
	}
	testutil.Eq(t, "committed start node enrich", enrich, map[string]any{
		"references": true, "public_pages": false, "images": false, "personal_channel": false,
	})
}
