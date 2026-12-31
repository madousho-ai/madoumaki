package nodes

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"

	"github.com/madousho-ai/madoumaki/internal/condexpr"
)

const (
	PortElse = "else"

	MaxSwitchBranches = 20

	CodeReserved = "reserved"
)

// A branch ID is an execution output's name, so it follows the node ID rule and cannot be a fixed port.
var branchIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,16}$`)

type SwitchBranch struct {
	ID   string
	Name string
	Expr string
	Refs []condexpr.Ref
}

type SwitchConfig struct {
	Branches []SwitchBranch
}

func (c SwitchConfig) MarshalJSON() ([]byte, error) {
	type branch struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Expr string `json:"expr"`
	}
	bs := make([]branch, len(c.Branches))
	for i, b := range c.Branches {
		bs[i] = branch{b.ID, b.Name, b.Expr}
	}
	return json.Marshal(struct {
		Branches []branch `json:"branches"`
	}{bs})
}

func (c *SwitchConfig) RefTexts() []RefText {
	out := make([]RefText, len(c.Branches))
	for i, b := range c.Branches {
		out[i] = RefText{Field: join(join("branches", idx(i)), "expr"), Text: b.Expr}
	}
	return out
}

// SwitchEval is one branch expression the node evaluated; branches after the one taken are not evaluated.
type SwitchEval struct {
	Branch string
	Value  *bool
	Reads  []condexpr.Read
	Error  *condexpr.Issue
}

type SwitchOutput struct {
	Branch string
	Evals  []SwitchEval
}

type switchNode struct{}

func (switchNode) Name() string { return KindSwitch }

func (switchNode) RefPrefix() string { return "sw" }

func (switchNode) ParseConfig(raw json.RawMessage) (Config, []FieldError) {
	var errs []FieldError
	o, ok := parseObj(raw, "", &errs)
	if !ok {
		return nil, errs
	}
	c := SwitchConfig{Branches: []SwitchBranch{}}
	if items, ok := o.array("branches"); ok {
		if len(items) > MaxSwitchBranches {
			o.fail("branches", CodeTooMany)
			items = nil
		}
		ids := map[string]bool{}
		for i, raw := range items {
			it, ok := parseObj(raw, join("branches", idx(i)), &errs)
			if !ok {
				continue
			}
			var b SwitchBranch
			if id, ok := it.str("id"); ok {
				switch {
				case id == PortElse || id == PortIn:
					it.fail("id", CodeReserved)
				case !branchIDRe.MatchString(id):
					it.fail("id", CodeInvalidChars)
				case ids[id]:
					it.fail("id", CodeDuplicate)
				}
				ids[id], b.ID = true, id
			}
			// The name is only a label for people; an empty one shows the branch ID.
			if raw, ok := it.get("name"); ok && !isNull(raw) {
				if name, ok := it.str("name"); ok {
					if code := labelName(name); name != "" && code != "" {
						it.fail("name", code)
					}
					b.Name = name
				}
			}
			if s, ok := it.str("expr"); ok {
				if s == "" {
					it.fail("expr", CodeRequired)
				} else if refs, iss := condexpr.Refs(s); iss != nil {
					from, to := iss.From, iss.To
					errs = append(errs, FieldError{Path: join(join("branches", idx(i)), "expr"), Code: iss.Code, From: &from, To: &to, Param: iss.Param, Detail: iss.Detail})
				} else {
					b.Expr, b.Refs = s, refs
				}
			}
			it.finish()
			c.Branches = append(c.Branches, b)
		}
	}
	o.finish()
	if len(errs) > 0 {
		return nil, errs
	}
	return &c, nil
}

func (switchNode) Bind(c Config, ctx ParseContext) []FieldError {
	sc, ok := c.(*SwitchConfig)
	if !ok || sc == nil {
		return nil
	}
	fields := make([]fieldRefs, len(sc.Branches))
	for i, b := range sc.Branches {
		fields[i] = fieldRefs{Field: join(join("branches", idx(i)), "expr"), Refs: b.Refs}
	}
	return bindRefs(ctx, fields)
}

// Ports grow one execution output per branch, in branch order, then the fixed else.
func (switchNode) Ports(c Config) []Port {
	out := []Port{{Name: PortIn, Kind: PortExecIn, Required: true}}
	if sc, ok := c.(*SwitchConfig); ok && sc != nil {
		for _, b := range sc.Branches {
			out = append(out, Port{Name: b.ID, Kind: PortExecOut})
		}
	}
	return append(out, Port{Name: PortElse, Kind: PortExecOut})
}

func (switchNode) AcceptsNil() bool { return true }

func (switchNode) Shape(Config, string) (condexpr.Shape, bool) { return condexpr.Shape{}, false }

func (switchNode) Warnings(context.Context, Checker, int64, Config) []Warning { return nil }

// Run takes the first branch whose expression is true, top down, and else when none is. An expression
// error fails the node rather than falling through to the next branch.
func (switchNode) Run(ctx context.Context, env Env, c Config, _ map[string]Value) (Result, error) {
	sc, ok := c.(*SwitchConfig)
	if !ok || sc == nil {
		return Result{}, fmt.Errorf("nodes: switch config is %T", c)
	}
	out := &SwitchOutput{Evals: []SwitchEval{}}
	for _, b := range sc.Branches {
		scope, values := env.Frame().exprValues(ctx, env, b.Refs)
		res, iss := condexpr.Eval(b.Expr, scope, values)
		ev := SwitchEval{Branch: b.ID, Reads: res.Reads}
		if iss != nil {
			ev.Error = iss
			out.Evals = append(out.Evals, ev)
			return Result{Step: StepOutput{Switch: out}}, &ExprError{Issue: *iss}
		}
		v := res.Value
		ev.Value = &v
		out.Evals = append(out.Evals, ev)
		if v {
			out.Branch = b.ID
			return Result{Port: b.ID, Step: StepOutput{Switch: out}}, nil
		}
	}
	out.Branch = PortElse
	return Result{Port: PortElse, Step: StepOutput{Switch: out}}, nil
}
