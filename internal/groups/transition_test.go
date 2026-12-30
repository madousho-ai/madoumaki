package groups

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/madousho-ai/madoumaki/internal/store"
)

func TestTransition(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	joined := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	present := store.Group{ID: 3, ChatID: -1001, Title: "测试群", Type: "supergroup", BotStatus: store.BotStatusPresent, JoinedAt: joined}
	cases := []struct {
		name        string
		cur         *store.Group
		mode        string
		allowlisted bool
		obs         Observation
		want        Result
	}{
		{
			name: "unregistered group in open mode is registered as present",
			mode: store.AccessModeOpen,
			obs: Observation{ChatID: -1001, Type: "supergroup", Title: new("测试群"), Present: new(true),
				Source: SourceUpdate, AddedBy: &Person{ID: 7, Name: "张三"}},
			want: Result{
				Group: &store.Group{ChatID: -1001, Title: "测试群", Type: "supergroup", BotStatus: store.BotStatusPresent,
					JoinedAt: now, AddedByID: new(int64(7)), AddedByName: new("张三")},
				GroupDirty: true,
				Effects:    []Effect{EffectSync},
			},
		},
		{
			name: "unregistered group not on the allowlist gets an admission request instead of a registration",
			mode: store.AccessModeAllowlist,
			obs: Observation{ChatID: -1001, Type: "supergroup", Title: new("测试群"), Present: new(true),
				Source: SourceUpdate, AddedBy: &Person{ID: 7, Name: "张三"}},
			want: Result{
				Request: &store.AdmissionRequest{ChatID: -1001, Title: "测试群", AddedByID: new(int64(7)), AddedByName: new("张三"),
					FirstSeenAt: now, LastSeenAt: now, Count: 1, Status: store.AdmissionPending},
				RequestDirty: true,
				Effects:      []Effect{EffectLeaveWithNotice},
			},
		},
		{
			name: "present group no longer on the allowlist leaves without a new request",
			cur:  &present,
			mode: store.AccessModeAllowlist,
			obs:  Observation{ChatID: -1001, Type: "supergroup", Title: new("测试群"), Present: new(true), Source: SourceProbe},
			want: Result{Group: &present, Effects: []Effect{EffectLeave}},
		},
		{
			name: "present group the bot is gone from becomes left at now",
			cur:  &present,
			mode: store.AccessModeOpen,
			obs:  Observation{ChatID: -1001, Present: new(false), Source: SourceUpdate},
			want: Result{
				Group: &store.Group{ID: 3, ChatID: -1001, Title: "测试群", Type: "supergroup", BotStatus: store.BotStatusLeft,
					JoinedAt: joined, LeftAt: &now},
				GroupDirty: true,
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Transition(c.cur, c.mode, c.allowlisted, nil, c.obs, now); !reflect.DeepEqual(got, c.want) {
				t.Errorf("Transition =\n%s\nwant\n%s", describe(got), describe(c.want))
			}
		})
	}
}

func describe(r Result) string {
	s := fmt.Sprintf("dirty group=%v request=%v effects=%v", r.GroupDirty, r.RequestDirty, r.Effects)
	if r.Group != nil {
		s += fmt.Sprintf("\ngroup %+v", *r.Group)
	}
	if r.Request != nil {
		s += fmt.Sprintf("\nrequest %+v", *r.Request)
	}
	return s
}

func TestPlanMigration(t *testing.T) {
	cases := []struct {
		name       string
		oldG, newG *store.Group
		want       MigrationPlan
	}{
		{"no old registration does nothing", nil, &store.Group{ID: 2, BotStatus: store.BotStatusPresent}, MigrationPlan{Noop: true}},
		{
			"left old row takes over a present new row",
			&store.Group{ID: 1, BotStatus: store.BotStatusLeft}, &store.Group{ID: 2, BotStatus: store.BotStatusPresent},
			MigrationPlan{DeleteID: 2, BotStatus: store.BotStatusPresent},
		},
		{"present old row without a new row stays present", &store.Group{ID: 1, BotStatus: store.BotStatusPresent}, nil, MigrationPlan{BotStatus: store.BotStatusPresent}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := PlanMigration(c.oldG, c.newG); got != c.want {
				t.Errorf("PlanMigration = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestModeAllows(t *testing.T) {
	cases := []struct {
		name        string
		mode        string
		allowlisted bool
		want        bool
	}{
		{"open mode allows any group", store.AccessModeOpen, false, true},
		{"allowlist mode blocks a group not on the list", store.AccessModeAllowlist, false, false},
		{"allowlist mode allows a listed group", store.AccessModeAllowlist, true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ModeAllows(c.mode, c.allowlisted); got != c.want {
				t.Errorf("ModeAllows(%q, %v) = %v, want %v", c.mode, c.allowlisted, got, c.want)
			}
		})
	}
}
