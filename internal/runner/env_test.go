package runner

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/material"
	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/records"
)

// research R25: a participant handed to a sub blueprint arrives without what the caller's frame looked
// up; the E2E tests cannot tell this apart because the callee looks the same things up again.
func TestWithoutLookupsDropsLookedUpParticipantDataOnly(t *testing.T) {
	bio := "简介"
	in := nodes.Arg{Snapshot: "sender", Value: nodes.ParticipantValue{
		ID: 7, Name: "Alice", Username: "alice", IsBot: true, IsPremium: true, IsChannel: true, Bio: &bio,
		PersonalChannel: &nodes.PersonalChannel{ID: -100, Title: "频道", Username: "ch", Subscribers: 3, Description: "d"},
		ChannelLooked:   true, IsAdmin: true, AdminLooked: true,
	}}

	got := withoutLookups(in)

	want := nodes.Arg{Snapshot: "sender", Value: nodes.ParticipantValue{
		ID: 7, Name: "Alice", Username: "alice", IsBot: true, IsPremium: true, IsChannel: true, Bio: &bio,
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("withoutLookups = %#v, want %#v", got, want)
	}
	p := in.Value.(nodes.ParticipantValue)
	if p.PersonalChannel == nil || !p.ChannelLooked || !p.IsAdmin || !p.AdminLooked {
		t.Fatalf("the argument passed in changed: %#v", p)
	}
}

func TestWithoutLookupsLeavesOtherValuesAlone(t *testing.T) {
	msg := nodes.MessageValue{Message: &material.Message{ID: 6}, Current: true}
	cases := []struct {
		name string
		in   nodes.Arg
	}{
		{"a message", nodes.Arg{Snapshot: "message", Value: msg}},
		{"text", nodes.Arg{Value: "价格"}},
		{"a number", nodes.Arg{Value: float64(3)}},
		{"nil", nodes.Arg{Snapshot: "reply_sender"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := withoutLookups(c.in); !reflect.DeepEqual(got, c.in) {
				t.Fatalf("withoutLookups = %#v, want %#v", got, c.in)
			}
		})
	}
}

// nilSource names the snapshot property a required input read nil from, so the call step's input shows
// got {snapshot, nil: true} (impl-notes「US2 裁定」).
func TestNilSourceNamesTheSnapshotPropertyAReferenceReadNilFrom(t *testing.T) {
	// A message without a reply: evt.reply_message and evt.reply_sender are nil.
	snap := material.Snapshot{Chat: material.Chat{ID: -100}, Message: &material.Message{ID: 6, From: &material.Person{ID: 7, Name: "Alice"}}}
	sub := &frame{execState: &execState{evt: nodes.EvtValue("message", snap)},
		inputs: map[string]nodes.Arg{"目标": {Snapshot: "reply_message"}, "词": {}}}
	cases := []struct {
		ref  string
		want string
	}{
		{"evt", "message"},
		{"evt.reply_message", "reply_message"},
		{"evt.reply_sender", "reply_sender"},
		{"input.目标", "reply_message"},
		{"input.词", ""},
		{"input.没有", ""},
		{"kv1", ""},
	}
	for _, c := range cases {
		t.Run(c.ref, func(t *testing.T) {
			if got := sub.nilSource(c.ref); got != c.want {
				t.Fatalf("nilSource(%q) = %q, want %q", c.ref, got, c.want)
			}
		})
	}
}

func TestNilSourceOnAMemberJoinEvt(t *testing.T) {
	f := &frame{execState: &execState{evt: nodes.EvtValue("member_join", material.Snapshot{})}}
	cases := []struct{ ref, want string }{
		{"evt", "member_join"},
		{"evt.inviter", "inviter"},
	}
	for _, c := range cases {
		t.Run(c.ref, func(t *testing.T) {
			if got := f.nilSource(c.ref); got != c.want {
				t.Fatalf("nilSource(%q) = %q, want %q", c.ref, got, c.want)
			}
		})
	}
}

// bypassFrame is a main frame whose call node c1 has a bypass row for sub blueprint row 9.
func bypassFrame(main bool, rows map[string]int64) *frame {
	subs := map[string]int64{"ka": 9, "kb": 10}
	s := &execState{bypasses: rows, loadSub: func(_ context.Context, key string) (*subGraph, error) {
		id, ok := subs[key]
		if !ok {
			return nil, errors.New("no such sub blueprint")
		}
		return &subGraph{bp: records.FrameBlueprint{ID: id, Key: key}}, nil
	}}
	return &frame{execState: s, main: main}
}

func TestBypassedOnlyWhenTheRowsCalleeIsTheOneTheNodeCalls(t *testing.T) {
	n := &blueprint.GraphNode{ID: "c1", Kind: nodes.KindCallBlueprint}
	cases := []struct {
		name   string
		main   bool
		rows   map[string]int64
		callee string
		want   bool
	}{
		{"row for the callee", true, map[string]int64{"c1": 9}, "ka", true},
		{"row for an earlier callee", true, map[string]int64{"c1": 9}, "kb", false},
		{"row for another node", true, map[string]int64{"c2": 9}, "ka", false},
		{"no rows", true, nil, "ka", false},
		{"callee that cannot be loaded", true, map[string]int64{"c1": 9}, "kz", false},
		{"not the main frame", false, map[string]int64{"c1": 9}, "ka", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := bypassFrame(c.main, c.rows)

			if got := f.bypassed(context.Background(), n, &nodes.CallConfig{Blueprint: c.callee}); got != c.want {
				t.Fatalf("bypassed = %v, want %v", got, c.want)
			}
		})
	}
}
