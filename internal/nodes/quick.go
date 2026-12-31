package nodes

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/madousho-ai/madoumaki/internal/condexpr"
	"github.com/madousho-ai/madoumaki/internal/material"
)

const (
	QuickNotAdmin        = "not_admin"
	QuickNotBot          = "not_bot"
	QuickNotAutoForward  = "not_auto_forward"
	QuickNotEdited       = "not_edited"
	QuickNotAddedByAdmin = "not_added_by_admin"
)

// QuickItem is one box of a quick condition. Expr is what the inspector shows as its equivalent condition
// expression; Holds is what actually runs. They sit in one table so a test can hold them equal row by row.
//
// The items are not compiled into condition expressions: an anonymous group admin has no evt.sender, so no
// expression says "is an admin" for them, and a failed admin list lookup must fail the step, where an
// expression reads it as false.
type QuickItem struct {
	Key   string
	Event string
	Expr  string
	Holds func(ctx context.Context, env Env, evt Evt) (bool, error)
}

var quickItems = []QuickItem{
	{QuickNotAdmin, EventMessage, "evt.sender != nil && !evt.sender.is_admin", notAdmin},
	{QuickNotBot, EventMessage, "evt.sender == nil || !evt.sender.is_bot", func(_ context.Context, _ Env, evt Evt) (bool, error) {
		p, ok := evt.Props[VarSender].Value.(ParticipantValue)
		return !ok || !p.IsBot, nil
	}},
	{QuickNotAutoForward, EventMessage, "!evt.message.is_automatic_forward", func(_ context.Context, _ Env, evt Evt) (bool, error) {
		return !evtMessage(evt).IsAutomaticForward, nil
	}},
	{QuickNotEdited, EventMessage, "!evt.message.is_edited", func(_ context.Context, _ Env, evt Evt) (bool, error) {
		return evtMessage(evt).EditDate == 0, nil
	}},
	{QuickNotBot, EventMemberJoin, "!evt.member.is_bot", func(_ context.Context, _ Env, evt Evt) (bool, error) {
		return !pv(evt.Props[VarMember].Value).IsBot, nil
	}},
	{QuickNotAddedByAdmin, EventMemberJoin, "!evt.member_join.added_by_admin", func(ctx context.Context, env Env, evt Evt) (bool, error) {
		j, ok := evt.Props[VarMemberJoin].Value.(JoinValue)
		if !ok || j.Join == nil {
			return true, nil
		}
		added, err := addedByAdmin(ctx, env, *j.Join)
		return !added, err
	}},
}

// QuickItems are the boxes a quick condition has on event, in display order; join requests have none.
func QuickItems(event string) []QuickItem {
	var out []QuickItem
	for _, it := range quickItems {
		if it.Event == event {
			out = append(out, it)
		}
	}
	return out
}

func quickItem(event, key string) (QuickItem, bool) {
	for _, it := range quickItems {
		if it.Event == event && it.Key == key {
			return it, true
		}
	}
	return QuickItem{}, false
}

func evtMessage(evt Evt) material.Message { return mv(evt.Props[VarMessage].Value) }

func notAdmin(ctx context.Context, env Env, evt Evt) (bool, error) {
	p, ok := evt.Props[VarSender].Value.(ParticipantValue)
	if !ok {
		// evt.sender is nil only for an anonymous group admin, who posts as the group: an admin all the same.
		return false, nil
	}
	if p.IsChannel {
		return true, nil
	}
	// A failed admin list read fails the step: treating everyone as a plain member would punish admins.
	admin, err := groupAdmin(ctx, env, p.ID)
	return !admin, err
}

// QuickConfig.Event is not stored: Bind fills it in from the parse context, which decides the boxes.
type QuickConfig struct {
	Event string
	Items map[string]bool
}

// DefaultQuickConfig is a newly placed quick condition: every box of event ticked.
func DefaultQuickConfig(event string) QuickConfig {
	c := QuickConfig{Event: event, Items: map[string]bool{}}
	for _, it := range QuickItems(event) {
		c.Items[it.Key] = true
	}
	return c
}

// The stored config is the boxes themselves, {"not_admin": true, ...}.
func (c QuickConfig) MarshalJSON() ([]byte, error) {
	if c.Items == nil {
		return []byte("{}"), nil
	}
	return json.Marshal(c.Items)
}

func knownQuickKey(k string) bool {
	for _, it := range quickItems {
		if it.Key == k {
			return true
		}
	}
	return false
}

type QuickOutput struct {
	Result bool
	Unmet  []string
}

type quickCondition struct{}

func (quickCondition) Name() string { return KindQuickCondition }

func (quickCondition) RefPrefix() string { return "q" }

func (quickCondition) ParseConfig(raw json.RawMessage) (Config, []FieldError) {
	var errs []FieldError
	o, ok := parseObj(raw, "", &errs)
	if !ok {
		return nil, errs
	}
	c := QuickConfig{Items: map[string]bool{}}
	for _, k := range sortedKeys(o.fields) {
		if knownQuickKey(k) {
			c.Items[k] = o.bool(k)
		}
	}
	o.finish()
	if len(errs) > 0 {
		return nil, errs
	}
	return &c, nil
}

// Bind checks the boxes against the event reaching the node: a ticked box of another event is not applicable.
func (quickCondition) Bind(c Config, ctx ParseContext) []FieldError {
	qc, ok := c.(*QuickConfig)
	if !ok || qc == nil {
		return nil
	}
	qc.Event = ctx.Event
	var errs []FieldError
	for _, k := range sortedKeys(qc.Items) {
		if _, ok := quickItem(ctx.Event, k); !ok && qc.Items[k] {
			errs = append(errs, FieldError{Path: k, Code: CodeNotApplicable})
		}
	}
	return errs
}

func (quickCondition) Ports(Config) []Port {
	return []Port{{Name: PortIn, Kind: PortExecIn, Required: true}, {Name: PortYes, Kind: PortExecOut}, {Name: PortNo, Kind: PortExecOut}}
}

func (quickCondition) AcceptsNil() bool { return false }

func (quickCondition) Shape(Config, string) (condexpr.Shape, bool) { return condexpr.Shape{}, false }

func (quickCondition) Warnings(context.Context, Checker, int64, Config) []Warning { return nil }

// Run checks every ticked box, in table order, even after one is unmet, so the step lists all of them.
func (quickCondition) Run(ctx context.Context, env Env, c Config, _ map[string]Value) (Result, error) {
	qc, ok := c.(*QuickConfig)
	if !ok || qc == nil {
		return Result{}, fmt.Errorf("nodes: quick condition config is %T", c)
	}
	evt := env.Frame().Evt
	out := &QuickOutput{Unmet: []string{}}
	for _, it := range QuickItems(evt.Event) {
		if !qc.Items[it.Key] {
			continue
		}
		holds, err := it.Holds(ctx, env, evt)
		if err != nil {
			// No Quick output: the step took no port, so it must not read as "no".
			return Result{}, fmt.Errorf("nodes: quick condition %s: %w", it.Key, err)
		}
		if !holds {
			out.Unmet = append(out.Unmet, it.Key)
		}
	}
	out.Result = len(out.Unmet) == 0
	port := PortNo
	if out.Result {
		port = PortYes
	}
	return Result{Port: port, Step: StepOutput{Quick: out}}, nil
}
