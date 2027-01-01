package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"

	"github.com/madousho-ai/madoumaki/internal/condexpr"
)

const (
	PortFailed = "failed"

	CodeInputRequired = "input_required"
	CodeInputUnknown  = "input_unknown"
)

// How a call into a sub blueprint ended, as the executor reports it.
const (
	CallReturned = "returned"
	CallStopped  = "stopped"
	CallFailed   = "failed"
	CallBypassed = "bypassed"
)

var blueprintKeyRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,16}$`)

// CallConfig.Callee is not stored: Bind fills it in from the parse context, and
// the node's data inputs (one per plain input, by plain input ID) come from it.
type CallConfig struct {
	Blueprint string
	Callee    *Signature
}

func (c CallConfig) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Blueprint string `json:"blueprint"`
	}{c.Blueprint})
}

// CallRequest is what a call node hands the executor. Inputs are keyed by plain
// input name, the way input.<name> reads them in the callee; an optional input
// left empty already holds its default, or nil.
type CallRequest struct {
	Blueprint string
	Callee    Signature
	Inputs    map[string]Arg
}

type CallResult struct {
	End string
}

// Caller is implemented by the executor's environment. It is not part of Env
// so that environments which never run a main blueprint need not provide it.
type Caller interface {
	Call(ctx context.Context, req CallRequest) (CallResult, error)
}

var (
	ErrCallUnsupported = errors.New("nodes: the environment cannot call a sub blueprint")
	ErrCalleeUnbound   = errors.New("nodes: call node was not bound to its sub blueprint")
	ErrCallEndUnknown  = errors.New("nodes: the executor reported an unknown call end")
)

type callBlueprint struct{}

func (callBlueprint) Name() string { return KindCallBlueprint }

func (callBlueprint) RefPrefix() string { return "call" }

func (callBlueprint) ParseConfig(raw json.RawMessage) (Config, []FieldError) {
	var errs []FieldError
	o, ok := parseObj(raw, "", &errs)
	if !ok {
		return nil, errs
	}
	var c CallConfig
	if k, ok := o.str("blueprint"); ok {
		if !blueprintKeyRe.MatchString(k) {
			o.fail("blueprint", CodeInvalidChars)
		}
		c.Blueprint = k
	}
	o.finish()
	if len(errs) > 0 {
		return nil, errs
	}
	return &c, nil
}

// Bind only attaches the callee's signature. Whether the callee exists, is
// broken or listens to another event is decided by the blueprint check, which
// knows the whole set; without a signature the inputs are not checked at all,
// so a missing callee gives one issue instead of one per input.
func (callBlueprint) Bind(c Config, ctx ParseContext) []FieldError {
	cc, ok := c.(*CallConfig)
	if !ok || cc == nil {
		return nil
	}
	cc.Callee = nil
	if sig, ok := ctx.Callees[cc.Blueprint]; ok {
		cc.Callee = &sig
	}
	return nil
}

func bindCallInputs(cc *CallConfig, ctx ParseContext, inputs map[string]Input) []FieldError {
	if cc.Callee == nil {
		return nil
	}
	var errs []FieldError
	for _, p := range cc.Callee.Inputs {
		path := join("inputs", p.ID)
		in, ok := inputs[p.ID]
		switch {
		case !ok:
			if p.Required {
				errs = append(errs, FieldError{Path: path, Code: CodeInputRequired, Param: p.Name})
			}
		case (in.Ref == "") == (in.Const == nil):
			errs = append(errs, FieldError{Path: path, Code: CodeUnknownValue})
		case constType(p.Type) != (in.Const != nil):
			// Messages and participants are references; text, number and bool are constants (FR-052).
			errs = append(errs, FieldError{Path: path, Code: CodeNotApplicable})
		case in.Const != nil:
			if code := constProblem(p.Type, in.Const); code != "" {
				errs = append(errs, FieldError{Path: path, Code: code})
			}
		default:
			if _, code := CheckPath(ctx, in.Ref, p.Type); code != "" {
				errs = append(errs, FieldError{Path: path, Code: code, Param: in.Ref})
			}
		}
	}
	for _, id := range sortedKeys(inputs) {
		if !hasPlainInput(cc.Callee.Inputs, id) {
			errs = append(errs, FieldError{Path: join("inputs", id), Code: CodeInputUnknown})
		}
	}
	return errs
}

func hasPlainInput(ps []PlainInput, id string) bool {
	for _, p := range ps {
		if p.ID == id {
			return true
		}
	}
	return false
}

func (callBlueprint) Ports(c Config) []Port {
	out := []Port{{Name: PortIn, Kind: PortExecIn, Required: true}, {Name: PortOut, Kind: PortExecOut}, {Name: PortFailed, Kind: PortExecOut}}
	if cc, ok := c.(*CallConfig); ok && cc != nil && cc.Callee != nil {
		for _, p := range cc.Callee.Inputs {
			out = append(out, Port{Name: p.ID, Kind: PortDataIn, Type: p.Type, Required: p.Required})
		}
	}
	return out
}

func (callBlueprint) AcceptsNil() bool { return false }

func (callBlueprint) Shape(Config, string) (condexpr.Shape, bool) { return condexpr.Shape{}, false }

func (callBlueprint) Warnings(context.Context, Checker, int64, Config) []Warning { return nil }

// Run gets its inputs from ReadInputs as Args by plain input ID, so the callee
// still knows which snapshot property a message or participant came from.
func (callBlueprint) Run(ctx context.Context, env Env, c Config, in map[string]Value) (Result, error) {
	cc, ok := c.(*CallConfig)
	if !ok || cc == nil || cc.Callee == nil {
		return Result{}, ErrCalleeUnbound
	}
	caller, ok := env.(Caller)
	if !ok {
		return Result{}, ErrCallUnsupported
	}
	req := CallRequest{Blueprint: cc.Blueprint, Callee: *cc.Callee, Inputs: map[string]Arg{}}
	for _, p := range cc.Callee.Inputs {
		if a, ok := in[p.ID].(Arg); ok {
			req.Inputs[p.Name] = a
			continue
		}
		var a Arg
		if len(p.Default) > 0 {
			var v any
			if err := json.Unmarshal(p.Default, &v); err != nil {
				return Result{}, err
			}
			a.Value = v
		}
		req.Inputs[p.Name] = a
	}
	res, err := caller.Call(ctx, req)
	if err != nil {
		return Result{}, err
	}
	switch res.End {
	case CallReturned, CallBypassed:
		return Result{Port: PortOut}, nil
	case CallFailed:
		return Result{Port: PortFailed}, nil
	case CallStopped:
		return Result{Stop: true}, nil
	}
	return Result{}, ErrCallEndUnknown
}
