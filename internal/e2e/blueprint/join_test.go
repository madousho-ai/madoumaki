//go:build integration

package blueprint_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/store"
	"github.com/madousho-ai/madoumaki/internal/testutil/bp"
	"github.com/madousho-ai/madoumaki/internal/testutil/faketg"
)

// joinMethod reads join.method from the material the decision step sent.
func joinMethod(t *testing.T, d recordDetail) string {
	t.Helper()
	if len(d.Trace.Steps) < 2 || d.Trace.Steps[1].Decision == nil {
		t.Fatalf("record %d has no decision step: %v", d.ID, stepKinds(d.Trace))
	}
	var m struct {
		Join struct {
			Method string `json:"method"`
		} `json:"join"`
	}
	if err := json.Unmarshal(d.Trace.Steps[1].Decision.Material, &m); err != nil {
		t.Fatalf("material %s: %v", d.Trace.Steps[1].Decision.Material, err)
	}
	return m.Join.Method
}

// BP-9 入群：有人加入才生成 member_join 任务；被提升、被限制但仍在群里、离群都不算。
func TestBP9_MemberJoin(t *testing.T) {
	t.Parallel()
	f := start(t, nil)
	src := bp.MemberJoinSource().Set("exclude", map[string]any{"bots": true, "added_by_admins": false})
	f.enable(t, "入群", bp.ChainFrom(src, bp.Decision(f.upstream(), bp.YesNo("spam", "是不是广告号")), bp.Record()))
	chat := f.Group.ChatID

	if got := f.TG.AllowedUpdates(); !slices.Contains(got, "chat_member") || !slices.Contains(got, "chat_join_request") {
		t.Fatalf("getUpdates allowed_updates %v lacks chat_member or chat_join_request", got)
	}

	f.TG.JoinMember(chat, 50, faketg.JoinOptions{})
	d := f.waitRecord(t, 1)
	if d.Event != "member_join" || d.Summary.Subject == nil || d.Summary.Subject.Name != "u50" || joinMethod(t, d) != "self" {
		t.Fatalf("self join record event %q subject %+v method %q, want member_join, u50, self", d.Event, d.Summary.Subject, joinMethod(t, d))
	}
	var row store.ExecutionRecord
	if err := f.DB.First(&row, d.ID).Error; err != nil {
		t.Fatal(err)
	}
	if row.SubjectTgID == nil || *row.SubjectTgID != 50 {
		t.Fatalf("record subject_tg_id %v, want 50", deref(row.SubjectTgID))
	}

	f.TG.SetMemberStatus(chat, memberID, models.ChatMemberTypeAdministrator)
	f.TG.SetMemberStatus(chat, otherID, models.ChatMemberTypeRestricted)
	f.TG.SetMemberStatus(chat, 50, models.ChatMemberTypeLeft)
	f.Settle(t)
	if n := f.recordCount(t); n != 1 {
		t.Fatalf("%d records after promote, restrict and leave, want still 1", n)
	}

	link := &models.ChatInviteLink{InviteLink: "https://t.me/+abcdef", Creator: models.User{ID: ownerID, FirstName: "Owner"}}
	cases := []struct {
		user int64
		opts faketg.JoinOptions
		want string
	}{
		{51, faketg.JoinOptions{InviteLink: link}, "invite_link"},
		{52, faketg.JoinOptions{By: otherID}, "added"},
		{53, faketg.JoinOptions{By: adminID, InviteLink: link, ViaJoinRequest: true}, "join_request"},
	}
	for i, c := range cases {
		f.TG.JoinMember(chat, c.user, c.opts)
		d := f.waitRecord(t, i+2)
		if got := joinMethod(t, d); got != c.want || d.Summary.Subject == nil || d.Summary.Subject.Name != "u"+itoa64(c.user) {
			t.Fatalf("join of %d: method %q subject %+v, want %q and u%d", c.user, got, d.Summary.Subject, c.want, c.user)
		}
	}
	f.Settle(t)
	if n := f.recordCount(t); n != 4 {
		t.Fatalf("%d records, want 4", n)
	}
}
