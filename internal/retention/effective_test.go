package retention

import (
	"reflect"
	"testing"
	"time"
)

func TestEffectiveOf(t *testing.T) {
	cases := []struct {
		name      string
		def       Limits
		exception *Limits
		own       Own
		want      Effective
	}{
		{"with no exception and no own setting the default applies",
			Limits{Records: 10000, Days: 90}, nil, Own{},
			Effective{Records: 10000, Days: 90, Cap: Limits{Records: 10000, Days: 90}}},
		{"an own setting stricter than the exception wins and the exception is the cap",
			Limits{Records: 10000, Days: 90}, &Limits{Records: 500, Days: 30}, Own{Records: new(200)},
			Effective{Records: 200, Days: 30, Cap: Limits{Records: 500, Days: 30}, CapCustom: true,
				Own: Own{Records: new(200)}}},
		{"an own setting wider than the exception is capped",
			Limits{Records: 10000, Days: 90}, &Limits{Records: 100, Days: 30}, Own{Records: new(200)},
			Effective{Records: 100, Days: 30, Cap: Limits{Records: 100, Days: 30}, CapCustom: true,
				Own: Own{Records: new(200)}, Capped: struct{ Records, Days bool }{Records: true}}},
		{"an own setting equal to the exception is not capped",
			Limits{Records: 10000, Days: 90}, &Limits{Records: 200, Days: 30}, Own{Records: new(200)},
			Effective{Records: 200, Days: 30, Cap: Limits{Records: 200, Days: 30}, CapCustom: true, Own: Own{Records: new(200)}}},
		{"an own setting under an unlimited cap is never capped",
			Limits{Records: -1, Days: -1}, nil, Own{Days: new(7)},
			Effective{Records: -1, Days: 7, Cap: Limits{Records: -1, Days: -1}, Own: Own{Days: new(7)}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := EffectiveOf(c.def, c.exception, c.own); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("EffectiveOf = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestPurgeDue(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name      string
		g         GroupState
		afterLeft time.Duration
		want      bool
	}{
		{"left two hours ago with a one hour delay is due",
			GroupState{BotStatus: "left", LeftAt: new(now.Add(-2 * time.Hour))}, time.Hour, true},
		{"left exactly one hour ago with a one hour delay is not yet due",
			GroupState{BotStatus: "left", LeftAt: new(now.Add(-time.Hour))}, time.Hour, false},
		{"a zero delay turns purging off",
			GroupState{BotStatus: "left", LeftAt: new(now.Add(-2 * time.Hour))}, 0, false},
		{"a bot back in the group keeps its data despite an old leave time",
			GroupState{BotStatus: "present", LeftAt: new(now.Add(-2 * time.Hour))}, time.Hour, false},
		{"a left group without a leave time is not due",
			GroupState{BotStatus: "left"}, time.Hour, false},
		{"already purged after this leave is not due again",
			GroupState{BotStatus: "left", LeftAt: new(now.Add(-2 * time.Hour)), PurgedAt: new(now.Add(-time.Hour))}, time.Hour, false},
		{"purged after an earlier leave is due again",
			GroupState{BotStatus: "left", LeftAt: new(now.Add(-2 * time.Hour)), PurgedAt: new(now.Add(-3 * time.Hour))}, time.Hour, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := purgeDue(c.g, c.afterLeft, now); got != c.want {
				t.Fatalf("purgeDue = %v, want %v", got, c.want)
			}
		})
	}
}
