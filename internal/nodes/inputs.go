package nodes

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
)

// Input is one entry of a node's inputs in the graph document: a reference
// path or a constant, never both. A data input that is not filled in is absent.
type Input struct {
	Ref   string          `json:"ref,omitempty"`
	Const json.RawMessage `json:"const,omitempty"`
}

// Frame is what one graph of an execution reads its data inputs, condition
// expressions and text templates from. Plain and Inputs are only set in a sub
// blueprint; Vars are the blueprint variables of this graph by blueprint ref.
type Frame struct {
	Evt    Evt
	InSub  bool
	Plain  []PlainInput
	Inputs map[string]Arg
	Vars   map[string]Value
}

// InputTrace is what a step records for one data input: what was filled in and
// what it read. For a message or participant Got.Snapshot names the snapshot
// property instead of copying the value.
type InputTrace struct {
	Ref   string
	Const json.RawMessage
	Got   InputGot
}

type InputGot struct {
	Snapshot string
	Nil      bool
	Value    any
}

func dataInputs(k Kind, c Config) []Port {
	var out []Port
	for _, p := range k.Ports(c) {
		if p.Kind == PortDataIn {
			out = append(out, p)
		}
	}
	return out
}

func constType(typ string) bool {
	return typ == TypeText || typ == TypeNumber || typ == TypeBool
}

func checkConst(typ string, raw json.RawMessage) bool {
	var err error
	switch typ {
	case TypeText:
		var s string
		err = json.Unmarshal(raw, &s)
	case TypeNumber:
		var n float64
		err = json.Unmarshal(raw, &n)
	case TypeBool:
		var b bool
		err = json.Unmarshal(raw, &b)
	default:
		return false
	}
	return err == nil
}

// subjectPaths are the only reference paths a record node's subject takes:
// a record is about the event itself or the message it replies to, never about
// a value passed in as a plain input.
var subjectPaths = map[string][]string{
	EventMessage:     {RootEvt, RootEvt + "." + VarMessage, RootEvt + "." + VarReplyMessage},
	EventMemberJoin:  {RootEvt},
	EventJoinRequest: {RootEvt},
}

// Bind binds a parsed node to its place in the graph: the node's own
// expressions, templates and event-dependent settings, then its data inputs.
// Field paths of data inputs are "inputs/<name>".
func Bind(kind string, c Config, ctx ParseContext, inputs map[string]Input) []FieldError {
	k, ok := Get(kind)
	if !ok {
		return nil
	}
	errs := k.Bind(c, ctx)
	if cc, ok := c.(*CallConfig); ok {
		return append(errs, bindCallInputs(cc, ctx, inputs)...)
	}
	ports := dataInputs(k, c)
	for _, p := range ports {
		path := join("inputs", p.Name)
		in, ok := inputs[p.Name]
		if !ok {
			if p.Required {
				errs = append(errs, FieldError{Path: path, Code: CodeRequired})
			}
			continue
		}
		switch {
		case (in.Ref == "") == (in.Const == nil):
			errs = append(errs, FieldError{Path: path, Code: CodeUnknownValue})
		case in.Const != nil:
			if !constType(p.Type) {
				errs = append(errs, FieldError{Path: path, Code: CodeNotApplicable})
			} else if !checkConst(p.Type, in.Const) {
				errs = append(errs, FieldError{Path: path, Code: CodeUnknownValue})
			}
		case kind == KindRecordSink && p.Name == PortSubject:
			if !slices.Contains(subjectPaths[ctx.Event], in.Ref) {
				errs = append(errs, FieldError{Path: path, Code: CodeRecordSubject, Param: in.Ref})
			}
		default:
			if _, code := CheckPath(ctx, in.Ref, p.Type); code != "" {
				errs = append(errs, FieldError{Path: path, Code: code, Param: in.Ref})
			}
		}
	}
	var extra []string
	for _, name := range sortedKeys(inputs) {
		if !slices.ContainsFunc(ports, func(p Port) bool { return p.Name == name }) {
			extra = append(extra, name)
		}
	}
	for _, name := range extra {
		errs = append(errs, FieldError{Path: join("inputs", name), Code: CodeUnknownValue})
	}
	return errs
}

func (f Frame) resolve(path string) (Arg, bool) {
	ctx := ParseContext{Event: f.Evt.Event, Inputs: f.Plain, InSub: f.InSub}
	if _, code := ResolvePath(ctx, path); code != "" {
		return Arg{}, false
	}
	if path == RootEvt {
		return f.Evt.Root(), true
	}
	if name, ok := cutRoot(path, RootInput); ok {
		return f.Inputs[name], true
	}
	name, _ := cutRoot(path, RootEvt)
	return f.Evt.Props[name], true
}

func cutRoot(path, root string) (string, bool) {
	if len(path) > len(root) && path[:len(root)] == root && path[len(root)] == '.' {
		return path[len(root)+1:], true
	}
	return "", false
}

// ReadInputs resolves a node's data inputs for Run, keyed by data input name,
// and returns what the step should record for each. A reference whose value
// does not exist this time (evt.reply_message without a reply) reads as nil.
func ReadInputs(kind string, c Config, f Frame, inputs map[string]Input) (map[string]Value, map[string]InputTrace, error) {
	k, ok := Get(kind)
	if !ok {
		return nil, nil, fmt.Errorf("nodes: unknown kind %q", kind)
	}
	values := map[string]Value{}
	traces := map[string]InputTrace{}
	for _, p := range dataInputs(k, c) {
		in, ok := inputs[p.Name]
		if !ok {
			continue
		}
		tr := InputTrace{Ref: in.Ref, Const: in.Const}
		if in.Const != nil {
			var v any
			if err := json.Unmarshal(in.Const, &v); err != nil {
				return nil, nil, fmt.Errorf("nodes: %s input %s: %w", kind, p.Name, err)
			}
			values[p.Name] = v
			if kind == KindCallBlueprint {
				values[p.Name] = Arg{Value: v}
			}
			tr.Got = InputGot{Value: v}
			traces[p.Name] = tr
			continue
		}
		a, ok := f.resolve(in.Ref)
		if !ok {
			return nil, nil, fmt.Errorf("nodes: %s input %s: unknown reference path %q", kind, p.Name, in.Ref)
		}
		if a.Value == nil && p.Required && !k.AcceptsNil() {
			return nil, nil, &NilInputError{Input: p.Name, Ref: in.Ref}
		}
		values[p.Name] = a.Value
		if kind == KindCallBlueprint {
			values[p.Name] = a
		}
		tr.Got = InputGot{Snapshot: a.Snapshot, Nil: a.Value == nil}
		if a.Snapshot == "" && !isEntity(a.Value) {
			tr.Got.Value = a.Value
		}
		traces[p.Name] = tr
	}
	return values, traces, nil
}

// NilInputError is a node failure, not an internal error: a required data
// input read nil this time (an anonymous admin as evt.sender, no reply behind
// evt.reply_message). ReadInputs is the only place that decides it.
type NilInputError struct {
	Input string
	Ref   string
}

func (e *NilInputError) Error() string {
	return "nodes: data input " + e.Input + " (" + e.Ref + ") is nil"
}

func isEntity(v Value) bool {
	return valueType(v) != ""
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
