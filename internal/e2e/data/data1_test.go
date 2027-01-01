//go:build integration

package data_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/config"
	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/fakellm"
)

func purgeAfterHour(c *config.Config) { c.Groups.RetentionAfterLeft = time.Hour }

// fillGroup gives the group one of everything a purge deletes or keeps: a main blueprint that
// decides, deletes and records (commit, version, record, action log, usage row), a group LLM upstream, a KV key,
// group settings and delegations, an allowlist entry and Root's exceptions.
func (e *env) fillGroup(t *testing.T, llm *fakellm.Server) {
	t.Helper()
	root := e.Root(t)
	gid := e.G.ID
	upID, presetID := e.PlatformUpstream(t, "plat", fakellm.ProtocolJev, llm.JevURL(), fakellm.Key, "jev-latest")
	bp.CommitMain(t, e, gid, e.Owner.TelegramID, bp.Chain(bp.Message,
		bp.Decision(bp.Platform(upID, presetID), bp.YesNo("spam", "垃圾?")), bp.Delete(), bp.Record()))
	e.send(t, 20, "加我赚钱", 1)
	e.WaitIdle(t)

	tplID := root.Post(t, "/api/root/llm-upstream-templates", map[string]any{"name": "tpl", "protocol": fakellm.ProtocolJev, "base_url": llm.JevURL()}).
		MustStatus(t, http.StatusCreated).ID(t)
	e.Owner.Post(t, testutil.GroupPath(gid, "llm-upstreams"), map[string]any{"template_id": tplID, "name": "byok", "key": "byok-key-1234"}).
		MustStatus(t, http.StatusCreated)
	v := "v"
	e.Owner.Post(t, testutil.GroupPath(gid, "kv", "edit"), map[string]any{"op": "set_string", "name": "k1", "value": v}).MustStatus(t, http.StatusOK)
	e.Owner.Put(t, testutil.GroupPath(gid, "settings"), map[string]any{"delete_service_messages": []string{"join"}, "mute_channel_as_ban": true}).
		MustStatus(t, http.StatusOK)
	e.Owner.Put(t, testutil.GroupPath(gid, "record-export-delegation"), map[string]any{"enabled": true}).MustStatus(t, http.StatusOK)
	e.Owner.Put(t, testutil.GroupPath(gid, "retention"), map[string]any{"records": 300, "days": nil}).MustStatus(t, http.StatusOK)

	root.Post(t, "/api/root/allowlist", map[string]any{"chat_id": e.G.ChatID}).MustStatus(t, http.StatusCreated)
	root.Put(t, "/api/root/groups/"+id(gid)+"/retention-cap", map[string]any{"records": 500, "days": 30}).MustStatus(t, http.StatusOK)
	root.Put(t, "/api/root/groups/"+id(gid)+"/kv", map[string]any{"item_limit": 7, "rate": nil, "burst": nil, "disabled": false}).MustStatus(t, http.StatusOK)
	root.Put(t, "/api/root/groups/"+id(gid)+"/limits", map[string]any{"blueprint_limit": 5, "llm_upstream_limit": nil}).MustStatus(t, http.StatusOK)
}

type groupCounts struct {
	records, actionLogs, versions, blueprints, commits, commitItems, bypasses, groupUpstreams, kvKeys, admins, usage int64
}

func (e *env) counts(t *testing.T) groupCounts {
	t.Helper()
	gid := e.G.ID
	return groupCounts{
		records: e.count(t, &store.ExecutionRecord{}, gid), actionLogs: e.count(t, &store.ActionLog{}, gid),
		versions: e.count(t, &store.BlueprintVersion{}, gid), blueprints: e.count(t, &store.Blueprint{}, gid),
		commits: e.count(t, &store.BlueprintCommit{}, gid), commitItems: e.commitItems(t, gid),
		bypasses: e.count(t, &store.BlueprintBypass{}, gid), groupUpstreams: e.count(t, &store.GroupLLMUpstream{}, gid),
		kvKeys: e.count(t, &store.GroupKVKey{}, gid), admins: e.count(t, &store.GroupAdmin{}, gid),
		usage: e.count(t, &store.UsageRecord{}, gid),
	}
}

// commitItems counts the commit items of the group's commits or blueprints; the table has no group_id.
func (e *env) commitItems(t *testing.T, groupID int64) int64 {
	t.Helper()
	var n int64
	if err := e.DB.Model(&store.BlueprintCommitItem{}).
		Where("commit_id IN (?) OR blueprint_id IN (?)",
			e.DB.Model(&store.BlueprintCommit{}).Select("id").Where("group_id = ?", groupID),
			e.DB.Model(&store.Blueprint{}).Select("id").Where("group_id = ?", groupID)).
		Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

func (e *env) allowlisted(t *testing.T, chatID int64) bool {
	t.Helper()
	var n int64
	if err := e.DB.Model(&store.GroupAllowlistEntry{}).Where("chat_id = ?", chatID).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n == 1
}

// DATA-1: an hour after the bot left, Sweep deletes the group's content and keeps the group row,
// usage, the allowlist entry and Root's exceptions.
func TestDATA1_PurgeAfterLeft(t *testing.T) {
	t.Parallel()
	llm := fakellm.New(t)
	clk := testutil.NewClock()
	e := start(t, testutil.AppOptions{LLM: llm, Clock: clk, Configure: purgeAfterHour}, testutil.GroupOptions{Members: []int64{20}})
	e.fillGroup(t, llm)
	before := e.counts(t)
	want := groupCounts{records: 1, actionLogs: 1, versions: 1, blueprints: 1, commits: 1, commitItems: 1, groupUpstreams: 1, kvKeys: 1, admins: 1, usage: 1}
	if before != want {
		t.Fatalf("before purge counts = %+v, want %+v", before, want)
	}

	e.kickBot(t)
	rg := e.rootGroup(t, e.G.ID)
	if rg.BotStatus != "left" || rg.LeftAt == nil || rg.PurgeAt == nil || rg.PurgedAt != nil {
		t.Fatalf("after the bot left root group = %+v, want left with purge_at and no purged_at", rg)
	}
	if got := rg.PurgeAt.Sub(*rg.LeftAt); got != time.Hour {
		t.Errorf("purge_at - left_at = %v, want 1h", got)
	}
	e.sweep(t)
	if got := e.counts(t); got != before {
		t.Fatalf("Sweep right after leaving deleted data: %+v, want %+v", got, before)
	}

	clk.Advance(2 * time.Hour)
	e.sweep(t)

	after := e.counts(t)
	if want := (groupCounts{usage: 1}); after != want {
		t.Errorf("after purge counts = %+v, want only the usage row %+v", after, want)
	}
	g := e.group(t, e.G.ID)
	if g.DeleteServiceMessages != "[]" || g.MuteChannelAsBan || g.RecordExportDelegation || g.RetentionRecords != nil {
		t.Errorf("group settings after purge: delete_service_messages=%s mute_channel_as_ban=%v record_export_delegation=%v retention_records=%v; want reset",
			g.DeleteServiceMessages, g.MuteChannelAsBan, g.RecordExportDelegation, g.RetentionRecords)
	}
	if g.HeadCommitID != nil || g.MainBlueprintDisabled {
		t.Errorf("group after purge: head_commit_id=%v main_blueprint_disabled=%v; want null and false", deref(g.HeadCommitID), g.MainBlueprintDisabled)
	}
	if g.UnboundReason == nil || *g.UnboundReason != "group_purged" {
		t.Errorf("service bot unbound_reason = %v, want group_purged", g.UnboundReason)
	}
	if g.RetentionCapRecords == nil || *g.RetentionCapRecords != 500 || g.RetentionCapDays == nil || *g.RetentionCapDays != 30 {
		t.Errorf("retention exception after purge = %v/%v, want 500/30", g.RetentionCapRecords, g.RetentionCapDays)
	}
	if !e.allowlisted(t, e.G.ChatID) {
		t.Error("allowlist entry was deleted")
	}
	rg = e.rootGroup(t, e.G.ID)
	if rg.PurgeAt != nil || rg.PurgedAt == nil || rg.LeftAt == nil {
		t.Fatalf("after purge root group purge_at=%v purged_at=%v left_at=%v, want only purged_at and left_at", rg.PurgeAt, rg.PurgedAt, rg.LeftAt)
	}
	// The clock moved 2h between leaving and sweeping.
	if d := rg.PurgedAt.Sub(*rg.LeftAt); d < 2*time.Hour || d > 2*time.Hour+time.Minute {
		t.Errorf("purged_at - left_at = %v, want about 2h", d)
	}
	if rg.KV.Limit != 7 || rg.Blueprints.Limit != 5 || !rg.Blueprints.Custom {
		t.Errorf("Root exceptions after purge: kv limit %d, blueprint limit %d custom %v; want 7, 5, true", rg.KV.Limit, rg.Blueprints.Limit, rg.Blueprints.Custom)
	}

	e.addBotBack(t)
	var layout struct {
		Head       *struct{} `json:"head"`
		Folders    []any     `json:"folders"`
		Blueprints []struct {
			ID      int64  `json:"id"`
			Key     string `json:"key"`
			IsMain  bool   `json:"is_main"`
			Version int    `json:"version"`
		} `json:"blueprints"`
	}
	e.Owner.Get(t, testutil.GroupPath(e.G.ID, "blueprints")).MustStatus(t, http.StatusOK).JSON(t, &layout)
	if layout.Head != nil || len(layout.Folders) != 0 || len(layout.Blueprints) != 1 ||
		layout.Blueprints[0].ID != 0 || layout.Blueprints[0].Key != "main" || !layout.Blueprints[0].IsMain || layout.Blueprints[0].Version != 0 {
		t.Errorf("after the bot came back blueprint list = %+v, want no head, no folders and only the never-committed main blueprint (id 0, version 0)", layout)
	}
	var sb struct {
		UnboundReason *string `json:"unbound_reason"`
	}
	e.Owner.Get(t, testutil.GroupPath(e.G.ID, "service-bot")).MustStatus(t, http.StatusOK).JSON(t, &sb)
	if sb.UnboundReason == nil || *sb.UnboundReason != "group_purged" {
		t.Errorf("service-bot unbound_reason = %v, want group_purged", sb.UnboundReason)
	}
}

// DATA-1: the bot coming back within the period keeps everything and clears left_at.
func TestDATA1_BackWithinPeriodKeepsData(t *testing.T) {
	t.Parallel()
	llm := fakellm.New(t)
	clk := testutil.NewClock()
	e := start(t, testutil.AppOptions{LLM: llm, Clock: clk, Configure: purgeAfterHour}, testutil.GroupOptions{Members: []int64{20}})
	e.fillGroup(t, llm)
	before := e.counts(t)

	e.kickBot(t)
	clk.Advance(30 * time.Minute)
	e.addBotBack(t)
	clk.Advance(2 * time.Hour)
	e.sweep(t)

	if got := e.counts(t); got != before {
		t.Errorf("counts after Sweep = %+v, want unchanged %+v", got, before)
	}
	rg := e.rootGroup(t, e.G.ID)
	if rg.BotStatus != "present" || rg.LeftAt != nil || rg.PurgeAt != nil || rg.PurgedAt != nil {
		t.Errorf("root group = %+v, want present, left_at null, no purge_at or purged_at", rg)
	}
	if g := e.group(t, e.G.ID); g.PurgedAt != nil {
		t.Errorf("purged_at = %v, want null", g.PurgedAt)
	}
}
