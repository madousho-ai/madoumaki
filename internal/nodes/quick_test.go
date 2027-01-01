package nodes

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/madousho-ai/madoumaki/internal/material"
)

// macroEnv runs quick conditions, switches and the condition nodes their
// equivalent expressions are checked with. adminCalls counts admin list reads.
type macroEnv struct {
	Env

	event      string
	snap       material.Snapshot
	admins     []Admin
	adminsErr  error
	adminCalls int
}

func (e *macroEnv) Snapshot() material.Snapshot { return e.snap }
func (e *macroEnv) Frame() Frame                { return Frame{Evt: EvtValue(e.event, e.snap)} }
func (e *macroEnv) RunAt() int64                { return 0 }
func (e *macroEnv) Admins(context.Context) ([]Admin, error) {
	e.adminCalls++
	return e.admins, e.adminsErr
}

// runBound parses, binds and runs one node of kind on env's event.
func runBound(t *testing.T, env *macroEnv, kind, raw string) (Result, error) {
	t.Helper()
	c := parseCfg(t, kind, raw)
	if errs := Bind(kind, c, ParseContext{Event: env.event}, nil); len(errs) != 0 {
		t.Fatalf("Bind(%s, %s) problems = %+v, want none", kind, raw, errs)
	}
	k, _ := Get(kind)
	return k.Run(context.Background(), env, c, nil)
}

// unmetOf is the step's unmet items, checked against its result; nil and
// empty both print as [].
func unmetOf(t *testing.T, res Result) string {
	t.Helper()
	q := res.Step.Quick
	if q == nil {
		t.Fatal("step has no quick condition output")
	}
	if q.Result != (res.Port == "yes") {
		t.Fatalf("step result %v, port %q", q.Result, res.Port)
	}
	return fmt.Sprint(q.Unmet)
}

var (
	dave = material.Person{ID: 44, Name: "Dave", IsBot: true}
	erin = material.Person{ID: 55, Name: "Erin"}
	// Telegram's GroupAnonymousBot, the From of an anonymous group admin's message.
	anonBot = material.Person{ID: 1087968824, Name: "Group", IsBot: true}
	// Alice and the bot Dave are admins; so is the channel's ID, which must not
	// make a message sent as that channel an admin's.
	macroAdmins = []Admin{{TgID: 11, Name: "Alice"}, {TgID: 44, Name: "Dave"}, {TgID: -1009999, Name: "频道"}}
	linkedChat  = material.Chat{ID: -1005555, Type: "channel", Title: "关联频道"}
)

// research R7: the equivalent expressions the inspector shows, by event and
// then by the item's key in the config (graph.md §2); both events have not_bot.
var quickExprs = map[string]map[string]string{
	"message": {
		"not_admin":        `evt.sender != nil && !evt.sender.is_admin`,
		"not_bot":          `evt.sender == nil || !evt.sender.is_bot`,
		"not_auto_forward": `!evt.message.is_automatic_forward`,
		"not_edited":       `!evt.message.is_edited`,
	},
	"member_join": {
		"not_bot":            `!evt.member.is_bot`,
		"not_added_by_admin": `!evt.member_join.added_by_admin`,
	},
}

type quickRow struct {
	name string
	snap material.Snapshot
	// item → whether it is met.
	want map[string]bool
}

func msgRow(name string, m *material.Message, admin, bot, autoForward, edited bool) quickRow {
	return quickRow{name, messageSnap(m), map[string]bool{
		"not_admin": !admin, "not_bot": !bot, "not_auto_forward": !autoForward, "not_edited": !edited,
	}}
}

func joinRow(name string, j *material.Join, bot, addedByAdmin bool) quickRow {
	return quickRow{name, material.Snapshot{V: 1, Event: "member_join", Chat: evtChat, Join: j},
		map[string]bool{"not_bot": !bot, "not_added_by_admin": !addedByAdmin}}
}

// G20: each item judged in Go (a quick condition with only that item checked)
// agrees with its equivalent expression (a condition node), and both give the
// result the row expects.
func TestQuickConditionItemsAgreeWithTheirEquivalentExpressions(t *testing.T) {
	rows := []quickRow{
		msgRow("an ordinary member", &material.Message{ID: 1, From: &carol, Text: "hi"}, false, false, false, false),
		msgRow("an admin", &material.Message{ID: 2, From: &alice, Text: "hi"}, true, false, false, false),
		msgRow("a bot", &material.Message{ID: 3, From: &bob, Text: "hi"}, false, true, false, false),
		msgRow("a bot that is an admin", &material.Message{ID: 4, From: &dave, Text: "hi"}, true, true, false, false),
		// FR-039: an anonymous admin counts as an admin; evt.sender is nil, so it is not a bot.
		msgRow("an anonymous admin", &material.Message{ID: 5, From: &anonBot, SenderChat: &evtChat, Text: "hi"}, true, false, false, false),
		// A channel identity is never an admin, even when its ID is in the admin list.
		msgRow("a channel identity", channelMsg, false, false, false, false),
		msgRow("an automatic forward from the linked channel",
			&material.Message{ID: 6, From: &material.Person{ID: 136817688, Name: "Channel", IsBot: true}, SenderChat: &linkedChat, IsAutomaticForward: true, Text: "转发"},
			false, false, true, false),
		msgRow("an edited message", &material.Message{ID: 7, From: &carol, EditDate: 500, Text: "hi"}, false, false, false, true),
		joinRow("joined by themselves", &material.Join{Member: carol, Actor: carol}, false, false),
		joinRow("a bot added by an admin", &material.Join{Member: bob, Actor: alice}, true, true),
		joinRow("added by an admin", &material.Join{Member: carol, Actor: alice}, false, true),
		joinRow("added by a member who is not an admin", &material.Join{Member: carol, Actor: erin}, false, false),
		joinRow("joined by an invite link", &material.Join{Member: carol, Actor: carol, InviteLink: &material.InviteLink{}}, false, false),
		// material.JoinMethod: an approved join request has the approving admin as the actor.
		joinRow("an approved join request", &material.Join{Member: carol, Actor: alice, ViaJoinRequest: true}, false, false),
	}
	for _, r := range rows {
		for item, want := range r.want {
			t.Run(r.name+"/"+item, func(t *testing.T) {
				expr := quickExprs[r.snap.Event][item]
				goEnv := &macroEnv{event: r.snap.Event, snap: r.snap, admins: macroAdmins}
				goRes, err := runBound(t, goEnv, "quick_condition", `{"`+item+`":true}`)
				if err != nil {
					t.Fatalf("quick condition error = %v", err)
				}
				exprEnv := &macroEnv{event: r.snap.Event, snap: r.snap, admins: macroAdmins}
				cond := fmt.Sprintf(`{"expr":%q}`, expr)
				exprRes, err := runBound(t, exprEnv, "condition", cond)
				if err != nil {
					t.Fatalf("equivalent expression %s error = %v", expr, err)
				}
				port := map[bool]string{true: "yes", false: "no"}[want]
				if goRes.Port != port || exprRes.Port != port {
					t.Fatalf("Go judgement → %q, %s → %q; want both %q", goRes.Port, expr, exprRes.Port, port)
				}
			})
		}
	}
}

func TestQuickConditionReportsEveryUnmetItemInTableOrder(t *testing.T) {
	all := `{"not_admin":true,"not_bot":true,"not_auto_forward":true,"not_edited":true}`
	cases := []struct {
		name  string
		msg   *material.Message
		port  string
		unmet string
	}{
		// E21.
		{"an anonymous admin", &material.Message{ID: 5, From: &anonBot, SenderChat: &evtChat, Text: "hi"}, "no", "[not_admin]"},
		{"an edited message from a bot that is an admin", &material.Message{ID: 4, From: &dave, EditDate: 9, Text: "hi"}, "no", "[not_admin not_bot not_edited]"},
		{"an ordinary member", &material.Message{ID: 1, From: &carol, Text: "hi"}, "yes", "[]"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := &macroEnv{event: "message", snap: messageSnap(c.msg), admins: macroAdmins}

			res, err := runBound(t, env, "quick_condition", all)

			if err != nil {
				t.Fatalf("Run error = %v", err)
			}
			if res.Port != c.port || unmetOf(t, res) != c.unmet {
				t.Fatalf("port %q unmet %s, want %q %s", res.Port, unmetOf(t, res), c.port, c.unmet)
			}
		})
	}
}

// FR-039: the anonymous admin's evt.sender stays nil after the quick condition.
func TestQuickConditionLeavesTheAnonymousAdminsSenderNil(t *testing.T) {
	env := &macroEnv{event: "message", snap: messageSnap(&material.Message{ID: 5, From: &anonBot, SenderChat: &evtChat}), admins: macroAdmins}

	if _, err := runBound(t, env, "quick_condition", `{"not_admin":true}`); err != nil {
		t.Fatalf("Run error = %v", err)
	}

	if got := env.Frame().Evt.Props["sender"]; !reflect.DeepEqual(got, Arg{Snapshot: "sender"}) {
		t.Fatalf("evt.sender = %+v, want nil", got)
	}
}

func TestQuickConditionOnAJoinRequestHasNoItemsAndGoesYes(t *testing.T) {
	snap := material.Snapshot{V: 1, Event: "join_request", Chat: evtChat, JoinRequest: &material.JoinRequest{Applicant: bob}}
	env := &macroEnv{event: "join_request", snap: snap}

	res, err := runBound(t, env, "quick_condition", `{}`)

	if err != nil || res.Port != "yes" || unmetOf(t, res) != "[]" {
		t.Fatalf("Run = port %q, unmet %s, err %v; want yes, [], nil", res.Port, unmetOf(t, res), err)
	}
}

// research R7: a failed admin list read fails the step; it is never taken to
// mean "not an admin".
func TestQuickConditionFailsWhenTheAdminListCannotBeRead(t *testing.T) {
	boom := errors.New("admins unavailable")
	cases := []struct {
		name  string
		event string
		snap  material.Snapshot
		cfg   string
	}{
		{"not_admin on an ordinary member's message", "message", messageSnap(&material.Message{ID: 1, From: &carol}), `{"not_admin":true}`},
		{"not_added_by_admin on a member someone added", "member_join",
			material.Snapshot{V: 1, Event: "member_join", Chat: evtChat, Join: &material.Join{Member: carol, Actor: erin}}, `{"not_added_by_admin":true}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := &macroEnv{event: c.event, snap: c.snap, adminsErr: boom}

			res, err := runBound(t, env, "quick_condition", c.cfg)

			if !errors.Is(err, boom) || res.Port != "" {
				t.Fatalf("Run = port %q, err %v; want no port and an error wrapping %v", res.Port, err, boom)
			}
		})
	}
}

func TestQuickConditionDoesNotReadTheAdminListForItemsThatNeedNoAdmins(t *testing.T) {
	env := &macroEnv{event: "message", snap: messageSnap(&material.Message{ID: 1, From: &carol}), adminsErr: errors.New("admins unavailable")}

	res, err := runBound(t, env, "quick_condition", `{"not_bot":true,"not_auto_forward":true,"not_edited":true}`)

	if err != nil || res.Port != "yes" || env.adminCalls != 0 {
		t.Fatalf("Run = port %q, err %v, %d admin list reads; want yes, nil, 0", res.Port, err, env.adminCalls)
	}
}

func TestQuickConditionPorts(t *testing.T) {
	k, ok := Get("quick_condition")
	if !ok {
		t.Fatal(`Get("quick_condition") not found`)
	}
	want := []Port{{Name: "in", Kind: "exec_in", Required: true}, {Name: "yes", Kind: "exec_out"}, {Name: "no", Kind: "exec_out"}}
	if got := k.Ports(parseCfg(t, "quick_condition", `{"not_admin":true}`)); !reflect.DeepEqual(got, want) {
		t.Fatalf("Ports = %+v, want %+v", got, want)
	}
}

func TestQuickConditionParseConfig(t *testing.T) {
	runParseErrCases(t, "quick_condition", []parseCase{
		{"a config that is not an object", `[]`, []gotErr{{Path: "", Code: "not_object"}}},
		{"an item that is not a bool", `{"not_admin":"yes"}`, []gotErr{{Path: "not_admin", Code: "unknown_value"}}},
		{"an item no event has", `{"not_spam":true}`, []gotErr{{Path: "not_spam", Code: "unknown_value"}}},
	})
}

// graph.md §2: the items depend on the event of the line, so an item checked
// on a line of an event that does not have it is a problem; left unchecked it
// is not.
func TestQuickConditionBindsItemsToTheEventOfTheLine(t *testing.T) {
	cases := []struct {
		name, event, cfg string
		want             []gotErr
	}{
		{"message items on a message line", "message", `{"not_admin":true,"not_bot":true,"not_auto_forward":true,"not_edited":true}`, []gotErr{}},
		{"member join items on a member join line", "member_join", `{"not_bot":true,"not_added_by_admin":true}`, []gotErr{}},
		{"not_admin checked on a member join line", "member_join", `{"not_admin":true}`, []gotErr{{Path: "not_admin", Code: "not_applicable"}}},
		{"not_added_by_admin checked on a message line", "message", `{"not_added_by_admin":true}`, []gotErr{{Path: "not_added_by_admin", Code: "not_applicable"}}},
		{"not_bot checked on a join request line", "join_request", `{"not_bot":true}`, []gotErr{{Path: "not_bot", Code: "not_applicable"}}},
		{"not_admin unchecked on a member join line", "member_join", `{"not_admin":false}`, []gotErr{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := parseCfg(t, "quick_condition", c.cfg)

			if got := flat(Bind("quick_condition", cfg, ParseContext{Event: c.event}, nil)); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("Bind problems = %+v, want %+v", got, c.want)
			}
		})
	}
}

// research R7: the inspector shows the expressions of the item table, and they
// are the ones the equivalence test above holds against the Go judgement.
func TestQuickItemsShowTheEquivalentExpressionsOfResearchR7(t *testing.T) {
	type row struct{ Key, Expr string }
	cases := []struct {
		event string
		want  []row
	}{
		{"message", []row{
			{"not_admin", quickExprs["message"]["not_admin"]}, {"not_bot", quickExprs["message"]["not_bot"]},
			{"not_auto_forward", quickExprs["message"]["not_auto_forward"]}, {"not_edited", quickExprs["message"]["not_edited"]},
		}},
		{"member_join", []row{{"not_bot", quickExprs["member_join"]["not_bot"]}, {"not_added_by_admin", quickExprs["member_join"]["not_added_by_admin"]}}},
		{"join_request", []row{}},
	}
	for _, c := range cases {
		t.Run(c.event, func(t *testing.T) {
			got := []row{}
			for _, it := range QuickItems(c.event) {
				got = append(got, row{it.Key, it.Expr})
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("QuickItems(%s) = %+v, want %+v", c.event, got, c.want)
			}
		})
	}
}

// FR-038: a newly placed quick condition has every box of its event ticked.
func TestDefaultQuickConfigTicksEveryBoxOfTheEvent(t *testing.T) {
	cases := []struct {
		event string
		want  map[string]bool
	}{
		{"message", map[string]bool{"not_admin": true, "not_bot": true, "not_auto_forward": true, "not_edited": true}},
		{"member_join", map[string]bool{"not_bot": true, "not_added_by_admin": true}},
		{"join_request", map[string]bool{}},
	}
	for _, c := range cases {
		t.Run(c.event, func(t *testing.T) {
			if got := DefaultQuickConfig(c.event).Items; !reflect.DeepEqual(got, c.want) {
				t.Fatalf("DefaultQuickConfig(%s).Items = %v, want %v", c.event, got, c.want)
			}
		})
	}
}

// An expression reading evt.member_join.added_by_admin takes a failed admin
// list read as "not added by an admin", as is_admin does (refs.go); only the
// quick condition fails the step instead.
func TestAddedByAdminReadsFalseInAnExpressionWhenTheAdminListCannotBeRead(t *testing.T) {
	snap := material.Snapshot{V: 1, Event: "member_join", Chat: evtChat, Join: &material.Join{Member: carol, Actor: alice}}
	env := &macroEnv{event: "member_join", snap: snap, adminsErr: errors.New("admins unavailable")}

	res, err := runBound(t, env, "condition", `{"expr":"evt.member_join.added_by_admin"}`)

	if err != nil || res.Port != "no" || env.adminCalls != 1 {
		t.Fatalf("Run = port %q, err %v, %d admin list reads; want no, nil, 1", res.Port, err, env.adminCalls)
	}
}
