package nodes

import (
	"context"
	"encoding/json"

	"github.com/madousho-ai/madoumaki/internal/condexpr"
	"github.com/madousho-ai/madoumaki/internal/material"
)

const (
	EventMessage     = material.EventMessage
	EventMemberJoin  = material.EventMemberJoin
	EventJoinRequest = material.EventJoinRequest
)

const (
	EnrichReferences      = "references"
	EnrichPublicPages     = "public_pages"
	EnrichImages          = "images"
	EnrichPersonalChannel = "personal_channel"
)

var enrichFields = []string{EnrichReferences, EnrichPublicPages, EnrichImages, EnrichPersonalChannel}

// Enrich is the material enrichment of one execution entry: the event source
// in the main blueprint, the start node in a sub blueprint.
type Enrich struct {
	References      bool
	PublicPages     bool
	Images          bool
	PersonalChannel bool
}

func (e *Enrich) flag(name string) *bool {
	switch name {
	case EnrichReferences:
		return &e.References
	case EnrichPublicPages:
		return &e.PublicPages
	case EnrichImages:
		return &e.Images
	case EnrichPersonalChannel:
		return &e.PersonalChannel
	}
	return nil
}

// EventSourceConfig.Event is not part of the stored config: the event source
// node's ID is its event, and Bind fills it in from the parse context.
type EventSourceConfig struct {
	Event  string
	Enrich Enrich
}

func DefaultSourceConfig(event string) EventSourceConfig {
	return EventSourceConfig{Event: event}
}

func (c EventSourceConfig) MarshalJSON() ([]byte, error) {
	e, err := enrichJSON(c.Event, c.Enrich)
	if err != nil {
		return nil, err
	}
	return append(append([]byte(`{"enrich":`), e...), '}'), nil
}

// enrichJSON writes only the enrich fields the event has.
func enrichJSON(event string, en Enrich) ([]byte, error) {
	fields := enrichFields
	if info, ok := Events[event]; ok {
		fields = info.Enrich
	}
	buf := []byte(`{`)
	for i, f := range fields {
		if i > 0 {
			buf = append(buf, ',')
		}
		b, err := json.Marshal(*en.flag(f))
		if err != nil {
			return nil, err
		}
		buf = append(buf, `"`+f+`":`...)
		buf = append(buf, b...)
	}
	return append(buf, '}'), nil
}

func parseEnrich(o *obj, key string) Enrich {
	var e Enrich
	raw, ok := o.get(key)
	if !ok || isNull(raw) {
		return e
	}
	sub, ok := parseObj(raw, join(o.path, key), o.errs)
	if !ok {
		return e
	}
	for _, f := range enrichFields {
		*e.flag(f) = sub.optBool(f)
	}
	sub.finish()
	return e
}

func bindEnrich(e Enrich, event, path string) []FieldError {
	info, ok := Events[event]
	if !ok {
		return nil
	}
	var errs []FieldError
	for _, f := range enrichFields {
		if *e.flag(f) && !contains(info.Enrich, f) {
			errs = append(errs, FieldError{Path: join(path, f), Code: CodeNotApplicable})
		}
	}
	return errs
}

type eventSource struct{}

func (eventSource) Name() string { return KindEventSource }

func (eventSource) RefPrefix() string { return "src" }

func (eventSource) ParseConfig(raw json.RawMessage) (Config, []FieldError) {
	var errs []FieldError
	o, ok := parseObj(raw, "", &errs)
	if !ok {
		return nil, errs
	}
	c := EventSourceConfig{Enrich: parseEnrich(o, "enrich")}
	o.finish()
	if len(errs) > 0 {
		return nil, errs
	}
	return &c, nil
}

func (eventSource) Bind(c Config, ctx ParseContext) []FieldError {
	sc, ok := c.(*EventSourceConfig)
	if !ok || sc == nil {
		return nil
	}
	sc.Event = ctx.Event
	return bindEnrich(sc.Enrich, ctx.Event, "enrich")
}

func (eventSource) Ports(Config) []Port {
	return []Port{{Name: PortOut, Kind: PortExecOut}}
}

func (eventSource) AcceptsNil() bool { return false }

func (eventSource) Shape(Config, string) (condexpr.Shape, bool) { return condexpr.Shape{}, false }

func (eventSource) Warnings(context.Context, Checker, int64, Config) []Warning { return nil }

func (eventSource) Run(context.Context, Env, Config, map[string]Value) (Result, error) {
	return Result{Port: PortOut}, nil
}

// Arg is a value a reference path or a plain input resolved to. Snapshot names
// the event snapshot property a message or participant came from, so the
// execution trace can say which one it was without copying it.
type Arg struct {
	Value    Value
	Snapshot string
}

// Evt is the evt value of one execution, shared by every frame of it.
type Evt struct {
	Event string
	Props map[string]Arg
}

func EvtValue(event string, snap material.Snapshot) Evt {
	e := Evt{Event: event, Props: map[string]Arg{}}
	for _, v := range Events[event].Vars {
		e.Props[v.Name] = Arg{Snapshot: v.Name}
	}
	set := func(name string, v Value) {
		if v != nil {
			e.Props[name] = Arg{Value: v, Snapshot: name}
		}
	}
	switch event {
	case EventMessage:
		if m := snap.Message; m != nil {
			set(VarMessage, MessageValue{Message: m, Current: true})
			set(VarSender, participant(m, snap.Chat.ID))
			if m.Reply != nil {
				set(VarReplyMessage, MessageValue{Message: m.Reply})
				set(VarReplySender, participant(m.Reply, snap.Chat.ID))
			}
		}
	case EventMemberJoin:
		if j := snap.Join; j != nil {
			set(VarMemberJoin, JoinValue{Join: j})
			set(VarMember, person(j.Member))
			if material.JoinMethod(*j) == material.JoinByAdded {
				set(VarInviter, person(j.Actor))
			}
		}
	case EventJoinRequest:
		if r := snap.JoinRequest; r != nil {
			set(VarJoinRequest, JoinRequestValue{JoinRequest: r})
			applicant := person(r.Applicant)
			bio := r.Bio
			applicant.Bio = &bio
			set(VarApplicant, applicant)
		}
	}
	return e
}

// Root is what a bare evt reference path stands for.
func (e Evt) Root() Arg {
	vs := Events[e.Event].Vars
	if len(vs) == 0 {
		return Arg{}
	}
	return e.Props[vs[0].Name]
}

func participant(m *material.Message, groupChatID int64) Value {
	switch {
	case m.SenderChat != nil && m.SenderChat.ID == groupChatID:
		// An anonymous group admin posts as the group itself; giving the group's
		// chat ID here would make milestone 5's kick target the group.
		return nil
	case m.SenderChat != nil:
		return channel(*m.SenderChat)
	case m.From != nil:
		return person(*m.From)
	}
	return nil
}

func person(p material.Person) ParticipantValue {
	return ParticipantValue{ID: p.ID, Name: p.Name, Username: deref(p.Username), IsBot: p.IsBot, IsPremium: p.IsPremium}
}

func channel(c material.Chat) ParticipantValue {
	return ParticipantValue{ID: c.ID, Name: c.Title, Username: deref(c.Username), IsChannel: true}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
