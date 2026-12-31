package nodes

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/material"
)

func sp(s string) *string { return &s }

var (
	evtChat = material.Chat{ID: -1001234, Type: "supergroup", Title: "群"}
	alice   = material.Person{ID: 11, Name: "Alice", Username: sp("alice"), IsPremium: true}
	bob     = material.Person{ID: 22, Name: "Bob", IsBot: true}
	carol   = material.Person{ID: 33, Name: "Carol"}

	aliceP = ParticipantValue{ID: 11, Name: "Alice", Username: "alice", IsPremium: true}
	bobP   = ParticipantValue{ID: 22, Name: "Bob", IsBot: true}
	carolP = ParticipantValue{ID: 33, Name: "Carol"}
)

func messageSnap(m *material.Message) material.Snapshot {
	return material.Snapshot{V: 1, Event: "message", Chat: evtChat, Message: m}
}

func TestEvtValueMessage(t *testing.T) {
	reply := &material.Message{ID: 4, Date: 100, From: &bob, Text: "旧消息"}
	withReply := &material.Message{ID: 5, Date: 200, From: &alice, Text: "hi", Reply: reply}
	plain := &material.Message{ID: 6, Date: 300, From: &carol, Text: "hello"}
	anonReply := &material.Message{ID: 7, Date: 400, From: &alice, Reply: &material.Message{
		ID: 3, From: &material.Person{ID: 1087968824, Name: "Group", IsBot: true}, SenderChat: &evtChat,
	}}
	cases := []struct {
		name string
		msg  *material.Message
		want map[string]Arg
	}{
		{"a reply: all four properties, each named after itself in the snapshot", withReply, map[string]Arg{
			"message":       {Value: MessageValue{Message: withReply, Current: true}, Snapshot: "message"},
			"sender":        {Value: aliceP, Snapshot: "sender"},
			"reply_message": {Value: MessageValue{Message: reply}, Snapshot: "reply_message"},
			"reply_sender":  {Value: bobP, Snapshot: "reply_sender"},
		}},
		{"no reply: reply_message and reply_sender are nil", plain, map[string]Arg{
			"message":       {Value: MessageValue{Message: plain, Current: true}, Snapshot: "message"},
			"sender":        {Value: carolP, Snapshot: "sender"},
			"reply_message": {Snapshot: "reply_message"},
			"reply_sender":  {Snapshot: "reply_sender"},
		}},
		{"a reply to an anonymous admin: reply_sender is nil", anonReply, map[string]Arg{
			"message":       {Value: MessageValue{Message: anonReply, Current: true}, Snapshot: "message"},
			"sender":        {Value: aliceP, Snapshot: "sender"},
			"reply_message": {Value: MessageValue{Message: anonReply.Reply}, Snapshot: "reply_message"},
			"reply_sender":  {Snapshot: "reply_sender"},
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := EvtValue("message", messageSnap(c.msg))
			want := Evt{Event: "message", Props: c.want}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("EvtValue =\n  %+v\nwant\n  %+v", got, want)
			}
		})
	}
}

// spec FR-039: an anonymous group admin posts as the group itself, and
// evt.sender is nil.
func TestEvtValueSenderIsNil(t *testing.T) {
	cases := []struct {
		name string
		msg  *material.Message
	}{
		{"an anonymous group admin posts as the group", &material.Message{
			ID: 8, From: &material.Person{ID: 1087968824, Name: "Group", IsBot: true}, SenderChat: &evtChat,
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := EvtValue("message", messageSnap(c.msg)).Props["sender"]
			want := Arg{Snapshot: "sender"}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("evt.sender = %+v, want %+v (nil)", got, want)
			}
		})
	}
}

var channelMsg = &material.Message{
	ID: 9, From: &material.Person{ID: 136817688, Name: "Channel", IsBot: true},
	SenderChat: &material.Chat{ID: -1009999, Type: "channel", Title: "频道", Username: sp("chan")},
}

// glossary「参与者」: a participant is a Telegram user or a channel identity,
// so a message sent as a channel has the channel as its sender.
func TestEvtValueChannelIdentitySender(t *testing.T) {
	got := EvtValue("message", messageSnap(channelMsg)).Props["sender"]
	want := Arg{Value: ParticipantValue{ID: -1009999, Name: "频道", Username: "chan", IsChannel: true}, Snapshot: "sender"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("evt.sender = %+v, want %+v", got, want)
	}
}

type adminsEnv struct {
	Env
	admins []Admin
}

func (e adminsEnv) Admins(context.Context) ([]Admin, error) { return e.admins, nil }

// glossary「参与者」: is_admin of a channel identity is always false, even when
// the synced admin list happens to hold the same ID.
func TestChannelIdentityIsNeverAdmin(t *testing.T) {
	sender := EvtValue("message", messageSnap(channelMsg)).Props["sender"].Value
	env := adminsEnv{admins: []Admin{{TgID: -1009999, Name: "频道"}}}
	got, ok := lookedUp(context.Background(), env, sender, []string{"evt.sender.is_admin"}, "evt.sender").(ParticipantValue)
	if !ok {
		t.Fatalf("looked-up sender is %T, want ParticipantValue", got)
	}
	if got.IsAdmin || !got.AdminLooked {
		t.Fatalf("looked-up sender IsAdmin = %v, AdminLooked = %v; want false, true", got.IsAdmin, got.AdminLooked)
	}
}

func TestEvtValueMemberJoin(t *testing.T) {
	added := &material.Join{Date: 10, Member: alice, Actor: bob}
	self := &material.Join{Date: 11, Member: carol, Actor: carol}
	cases := []struct {
		name string
		join *material.Join
		want map[string]Arg
	}{
		{"added by someone: the inviter is who added them", added, map[string]Arg{
			"member_join": {Value: JoinValue{Join: added}, Snapshot: "member_join"},
			"member":      {Value: aliceP, Snapshot: "member"},
			"inviter":     {Value: bobP, Snapshot: "inviter"},
		}},
		{"joined by themselves: there is no inviter", self, map[string]Arg{
			"member_join": {Value: JoinValue{Join: self}, Snapshot: "member_join"},
			"member":      {Value: carolP, Snapshot: "member"},
			"inviter":     {Snapshot: "inviter"},
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := EvtValue("member_join", material.Snapshot{V: 1, Event: "member_join", Chat: evtChat, Join: c.join})
			want := Evt{Event: "member_join", Props: c.want}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("EvtValue =\n  %+v\nwant\n  %+v", got, want)
			}
		})
	}
}

func TestEvtValueJoinRequest(t *testing.T) {
	r := &material.JoinRequest{Date: 12, Applicant: alice, Bio: "卖号"}
	got := EvtValue("join_request", material.Snapshot{V: 1, Event: "join_request", Chat: evtChat, JoinRequest: r})
	want := Evt{Event: "join_request", Props: map[string]Arg{
		"join_request": {Value: JoinRequestValue{JoinRequest: r}, Snapshot: "join_request"},
		"applicant":    {Value: ParticipantValue{ID: 11, Name: "Alice", Username: "alice", IsPremium: true, Bio: sp("卖号")}, Snapshot: "applicant"},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("EvtValue =\n  %+v\nwant\n  %+v", got, want)
	}
}

func TestEvtRoot(t *testing.T) {
	m := &material.Message{ID: 5, From: &alice}
	j := &material.Join{Member: alice, Actor: alice}
	r := &material.JoinRequest{Applicant: alice}
	cases := []struct {
		name string
		evt  Evt
		want Arg
	}{
		{"a message event: evt is the message", EvtValue("message", messageSnap(m)),
			Arg{Value: MessageValue{Message: m, Current: true}, Snapshot: "message"}},
		{"a member join: evt is the member join", EvtValue("member_join", material.Snapshot{Event: "member_join", Chat: evtChat, Join: j}),
			Arg{Value: JoinValue{Join: j}, Snapshot: "member_join"}},
		{"a join request: evt is the join request", EvtValue("join_request", material.Snapshot{Event: "join_request", Chat: evtChat, JoinRequest: r}),
			Arg{Value: JoinRequestValue{JoinRequest: r}, Snapshot: "join_request"}},
		{"an unknown event has no root", Evt{Event: "edited_message"}, Arg{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.evt.Root(); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("Root() = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestReadInputs(t *testing.T) {
	withConstKind(t)
	reply := &material.Message{ID: 4, From: &bob}
	withReply := &material.Message{ID: 5, From: &alice, Reply: reply}
	plain := &material.Message{ID: 6, From: &carol}
	replyFrame := Frame{Evt: EvtValue("message", messageSnap(withReply))}
	plainFrame := Frame{Evt: EvtValue("message", messageSnap(plain))}
	subFrame := Frame{
		Evt:   EvtValue("message", messageSnap(plain)),
		InSub: true,
		Plain: []PlainInput{
			{ID: "i_p", Name: "目标", Type: "participant", Required: true},
			{ID: "i_kw", Name: "关键词", Type: "text"},
		},
		Inputs: map[string]Arg{
			"目标":  {Value: bobP, Snapshot: "reply_sender"},
			"关键词": {Value: "价格"},
		},
	}
	cases := []struct {
		name       string
		kind       string
		cfg        string
		frame      Frame
		inputs     map[string]Input
		wantValues map[string]Value
		wantTraces map[string]InputTrace
	}{
		{"a participant read names its snapshot property and copies no value", "ban", `{}`, replyFrame,
			map[string]Input{"participant": ref("evt.reply_sender")},
			map[string]Value{"participant": bobP},
			map[string]InputTrace{"participant": {Ref: "evt.reply_sender", Got: InputGot{Snapshot: "reply_sender"}}}},
		{"a message read names its snapshot property and copies no value", "delete_message", `{}`, replyFrame,
			map[string]Input{"message": ref("evt.reply_message")},
			map[string]Value{"message": MessageValue{Message: reply}},
			map[string]InputTrace{"message": {Ref: "evt.reply_message", Got: InputGot{Snapshot: "reply_message"}}}},
		{"bare evt on a message event reads the message", "delete_message", `{}`, replyFrame,
			map[string]Input{"message": ref("evt")},
			map[string]Value{"message": MessageValue{Message: withReply, Current: true}},
			map[string]InputTrace{"message": {Ref: "evt", Got: InputGot{Snapshot: "message"}}}},
		{"an optional reference that is nil this time is marked nil", "send_message", fmt.Sprintf(sendCfg, "hi"), plainFrame,
			map[string]Input{"@reply": ref("evt.reply_message"), "@mention": ref("evt.sender")},
			map[string]Value{"@reply": nil, "@mention": carolP},
			map[string]InputTrace{
				"@reply":   {Ref: "evt.reply_message", Got: InputGot{Snapshot: "reply_message", Nil: true}},
				"@mention": {Ref: "evt.sender", Got: InputGot{Snapshot: "sender"}},
			}},
		{"optional inputs left out are absent", "send_message", fmt.Sprintf(sendCfg, "hi"), plainFrame,
			nil, map[string]Value{}, map[string]InputTrace{}},
		{"constants are read and written into the trace as values", kindConstTest, `{}`, plainFrame,
			map[string]Input{"kw": cnst(`"价格"`), "n": cnst(`3`), "b": cnst(`true`)},
			map[string]Value{"kw": "价格", "n": float64(3), "b": true},
			map[string]InputTrace{
				"kw": {Const: json.RawMessage(`"价格"`), Got: InputGot{Value: "价格"}},
				"n":  {Const: json.RawMessage(`3`), Got: InputGot{Value: float64(3)}},
				"b":  {Const: json.RawMessage(`true`), Got: InputGot{Value: true}},
			}},
		{"in a sub blueprint input.<name> reads the frame's inputs, not evt", "ban", `{}`, subFrame,
			map[string]Input{"participant": ref("input.目标")},
			map[string]Value{"participant": bobP},
			map[string]InputTrace{"participant": {Ref: "input.目标", Got: InputGot{Snapshot: "reply_sender"}}}},
		{"a text plain input is written into the trace as its value", kindConstTest, `{}`, subFrame,
			map[string]Input{"kw": ref("input.关键词")},
			map[string]Value{"kw": "价格"},
			map[string]InputTrace{"kw": {Ref: "input.关键词", Got: InputGot{Value: "价格"}}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			values, traces, err := ReadInputs(c.kind, parseCfg(t, c.kind, c.cfg), c.frame, c.inputs)
			if err != nil {
				t.Fatalf("ReadInputs error = %v, want none", err)
			}
			if !reflect.DeepEqual(values, c.wantValues) {
				t.Errorf("values =\n  %#v\nwant\n  %#v", values, c.wantValues)
			}
			if !reflect.DeepEqual(traces, c.wantTraces) {
				t.Errorf("traces =\n  %+v\nwant\n  %+v", traces, c.wantTraces)
			}
		})
	}
}

// The error text is not part of any contract; what matters is that the node
// does not get values to run on.
func TestReadInputsFails(t *testing.T) {
	anon := &material.Message{ID: 8, From: &material.Person{ID: 1087968824, Name: "Group", IsBot: true}, SenderChat: &evtChat}
	plain := &material.Message{ID: 6, From: &carol}
	cases := []struct {
		name   string
		kind   string
		frame  Frame
		inputs map[string]Input
	}{
		{"spec.md edge cases: a required input that reads nil fails the node", "ban",
			Frame{Evt: EvtValue("message", messageSnap(anon))},
			map[string]Input{"participant": ref("evt.sender")}},
		{"spec.md edge cases (cf. E10): a required evt.reply_message without a reply fails the node", "delete_message",
			Frame{Evt: EvtValue("message", messageSnap(plain))},
			map[string]Input{"message": ref("evt.reply_message")}},
		{"a reference path that does not resolve in this frame fails", "ban",
			Frame{Evt: EvtValue("message", messageSnap(plain))},
			map[string]Input{"participant": ref("input.目标")}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			values, traces, err := ReadInputs(c.kind, parseCfg(t, c.kind, `{}`), c.frame, c.inputs)
			if err == nil {
				t.Fatalf("ReadInputs = %#v, %+v, nil; want an error", values, traces)
			}
			if values != nil || traces != nil {
				t.Fatalf("ReadInputs on error = %#v, %+v; want nil maps", values, traces)
			}
		})
	}
}
