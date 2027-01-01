package nodes

import (
	"context"
	"strings"

	"github.com/madousho-ai/madoumaki/internal/condexpr"
	"github.com/madousho-ai/madoumaki/internal/material"
)

var RunShape = condexpr.Shape{Kind: condexpr.KindStruct, Fields: map[string]condexpr.Shape{"at": num}}

type RefText struct {
	Field    string
	Text     string
	Template bool
}

type RefConfig interface {
	RefTexts() []RefText
}

// fieldRefs are the roots one condition expression or text template reads.
type fieldRefs struct {
	Field string
	Refs  []condexpr.Ref
}

func plainShape(typ string) condexpr.Shape {
	switch typ {
	case TypeText:
		return str
	case TypeNumber:
		return num
	case TypeBool:
		return flag
	}
	if sh, ok := TypeShape(typ); ok {
		return sh
	}
	return condexpr.Shape{Kind: condexpr.KindAny}
}

func evtShape(event string) condexpr.Shape {
	s := condexpr.Shape{Kind: condexpr.KindStruct, Fields: map[string]condexpr.Shape{}}
	for _, v := range Events[event].Vars {
		sh := plainShape(v.Type)
		sh.Nullable = v.Nullable
		s.Fields[v.Name] = sh
	}
	return s
}

func inputShape(inputs []PlainInput) condexpr.Shape {
	s := condexpr.Shape{Kind: condexpr.KindStruct, Fields: map[string]condexpr.Shape{}}
	for _, in := range inputs {
		s.Fields[in.Name] = plainShape(in.Type)
	}
	return s
}

// ExprScope is the part of a condition expression or text template scope the
// parse context decides: evt, input (only in a sub blueprint) and run. The
// blueprint variables of the same graph are added by the caller.
func ExprScope(ctx ParseContext) condexpr.Scope {
	scope := condexpr.Scope{RootEvt: evtShape(ctx.Event), RootRun: RunShape}
	if ctx.InSub {
		scope[RootInput] = inputShape(ctx.Inputs)
	}
	return scope
}

func bindRefs(ctx ParseContext, fields []fieldRefs) []FieldError {
	var errs []FieldError
	for _, f := range fields {
		for _, r := range f.Refs {
			code := ""
			switch r.Root {
			case RootEvt:
				if r.Field != "" {
					if _, c := ResolvePath(ctx, RootEvt+"."+r.Field); c != "" {
						code = c
					}
				}
			case RootInput:
				switch {
				case !ctx.InSub:
					code = CodeInputOutsideSub
				case r.Field != "":
					if _, ok := ctx.input(r.Field); !ok {
						code = CodeRefUnknown
					}
				}
			}
			if code == "" {
				continue
			}
			from, to := r.From, r.To
			param := r.Root
			if r.Field != "" {
				param += "." + r.Field
			}
			errs = append(errs, FieldError{Path: f.Field, Code: code, From: &from, To: &to, Param: param})
		}
	}
	return errs
}

const (
	lookupProfile = iota
	lookupPersonalChannel
	lookupAdmin
)

var participantLookups = map[string]int{
	"bio":              lookupProfile,
	"personal_channel": lookupPersonalChannel,
	"is_admin":         lookupAdmin,
	"added_by_admin":   lookupAdmin,
}

// A failed admin lookup reads as "not an admin": admin-only commands then fail
// closed, and punishing an admin is still refused by the action itself. The
// quick condition does not use this, see quick.go.
func isGroupAdmin(ctx context.Context, env Env, p ParticipantValue) bool {
	if p.IsChannel {
		return false
	}
	ok, _ := groupAdmin(ctx, env, p.ID)
	return ok
}

func groupAdmin(ctx context.Context, env Env, tgID int64) (bool, error) {
	admins, err := env.Admins(ctx)
	if err != nil {
		return false, err
	}
	for _, a := range admins {
		if a.TgID == tgID {
			return true, nil
		}
	}
	return false, nil
}

// addedByAdmin reports whether a group admin added the member; joining any other way is not.
func addedByAdmin(ctx context.Context, env Env, j material.Join) (bool, error) {
	if material.JoinMethod(j) != material.JoinByAdded {
		return false, nil
	}
	return groupAdmin(ctx, env, j.Actor.ID)
}

func needsLookup(paths []string, prefix string, what int) bool {
	for _, p := range paths {
		if p == prefix {
			return true
		}
		rest, ok := strings.CutPrefix(p, prefix+".")
		if !ok {
			continue
		}
		field, _, _ := strings.Cut(rest, ".")
		if l, ok := participantLookups[field]; ok && l == what {
			return true
		}
	}
	return false
}

func lookedUp(ctx context.Context, env Env, v Value, paths []string, prefix string) Value {
	if j, ok := v.(JoinValue); ok {
		if !j.AdminLooked && j.Join != nil && needsLookup(paths, prefix, lookupAdmin) {
			j.AddedByAdmin, _ = addedByAdmin(ctx, env, *j.Join)
			j.AdminLooked = true
		}
		return j
	}
	p, ok := v.(ParticipantValue)
	if !ok {
		return v
	}
	if p.Bio == nil {
		bio := ""
		if needsLookup(paths, prefix, lookupProfile) {
			if lk := env.Profile(ctx, p.ID); lk.Data != nil && lk.Data.Bio != nil {
				bio = *lk.Data.Bio
			}
		}
		p.Bio = &bio
	}
	if !p.ChannelLooked && needsLookup(paths, prefix, lookupPersonalChannel) {
		p.PersonalChannel = env.PersonalChannel(ctx, p)
		p.ChannelLooked = true
	}
	if !p.AdminLooked && needsLookup(paths, prefix, lookupAdmin) {
		p.IsAdmin = isGroupAdmin(ctx, env, p)
		p.AdminLooked = true
	}
	return p
}

// exprValues builds the scope a condition expression or text template is
// evaluated in. Looked-up participant data (bio, personal channel, admin
// status) is fetched only when a path reads it.
func (f Frame) exprValues(ctx context.Context, env Env, refs []condexpr.Ref) (condexpr.Scope, map[string]any) {
	chat := env.Snapshot().Chat
	paths := map[string][]string{}
	for _, r := range refs {
		paths[r.Root] = append(paths[r.Root], r.Paths...)
	}
	scope := condexpr.Scope{RootRun: RunShape, RootEvt: evtShape(f.Evt.Event)}
	values := map[string]any{RootRun: map[string]any{"at": env.RunAt()}}
	ev := map[string]any{}
	for _, v := range Events[f.Evt.Event].Vars {
		prefix := RootEvt + "." + v.Name
		_, ev[v.Name] = ExprValue(lookedUp(ctx, env, f.Evt.Props[v.Name].Value, paths[RootEvt], prefix), v.Type, chat)
	}
	values[RootEvt] = ev
	if f.InSub {
		scope[RootInput] = inputShape(f.Plain)
		in := map[string]any{}
		for _, p := range f.Plain {
			a := f.Inputs[p.Name]
			switch p.Type {
			case TypeText, TypeNumber, TypeBool:
				in[p.Name] = a.Value
			default:
				_, in[p.Name] = ExprValue(lookedUp(ctx, env, a.Value, paths[RootInput], RootInput+"."+p.Name), p.Type, chat)
			}
		}
		values[RootInput] = in
	}
	for _, r := range refs {
		if r.Root == RootEvt || r.Root == RootInput || r.Root == RootRun {
			continue
		}
		if _, done := scope[r.Root]; done {
			continue
		}
		scope[r.Root], values[r.Root] = ExprValue(f.Vars[r.Root], "", chat)
	}
	return scope, values
}
