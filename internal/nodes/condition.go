package nodes

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/madousho-ai/madoumaki/internal/condexpr"
)

type ConditionConfig struct {
	Expr string
	Refs []condexpr.Ref
}

func (c *ConditionConfig) RefTexts() []RefText {
	return []RefText{{Field: "expr", Text: c.Expr, Template: false}}
}

type ConditionOutput struct {
	Expr   string
	Result *bool
	Reads  []condexpr.Read
	Error  *condexpr.Issue
}

type ExprError struct {
	Issue condexpr.Issue
}

func (e *ExprError) Error() string { return "nodes: condition " + e.Issue.Code }

type condition struct{}

func (condition) Name() string { return KindCondition }

func (condition) RefPrefix() string { return "c" }

func (condition) ParseConfig(raw json.RawMessage) (Config, []FieldError) {
	var errs []FieldError
	o, ok := parseObj(raw, "", &errs)
	if !ok {
		return nil, errs
	}
	var c ConditionConfig
	if s, ok := o.str("expr"); ok {
		if s == "" {
			o.fail("expr", CodeRequired)
		} else if refs, iss := condexpr.Refs(s); iss != nil {
			from, to := iss.From, iss.To
			errs = append(errs, FieldError{Path: "expr", Code: iss.Code, From: &from, To: &to, Param: iss.Param, Detail: iss.Detail})
		} else {
			c.Expr = s
			c.Refs = refs
		}
	}
	o.finish()
	if len(errs) > 0 {
		return nil, errs
	}
	return &c, nil
}

func (condition) Bind(c Config, ctx ParseContext) []FieldError {
	cc, ok := c.(*ConditionConfig)
	if !ok || cc == nil {
		return nil
	}
	return bindRefs(ctx, []fieldRefs{{Field: "expr", Refs: cc.Refs}})
}

func (condition) Ports(Config) []Port {
	return []Port{{Name: PortIn, Kind: PortExecIn, Required: true}, {Name: PortYes, Kind: PortExecOut}, {Name: PortNo, Kind: PortExecOut}}
}

func (condition) AcceptsNil() bool { return true }

func (condition) Shape(Config, string) (condexpr.Shape, bool) { return condexpr.Shape{}, false }

func (condition) Warnings(context.Context, Checker, int64, Config) []Warning { return nil }

func (condition) Run(ctx context.Context, env Env, c Config, _ map[string]Value) (Result, error) {
	cc, ok := c.(*ConditionConfig)
	if !ok || cc == nil {
		return Result{}, fmt.Errorf("nodes: condition config is %T", c)
	}
	scope, values := env.Frame().exprValues(ctx, env, cc.Refs)
	// 每次执行都按这次的值重新编译、不缓存：保存之后LLM上游的协议可能变了，只有用这次的形状重新编译，才报得出「字段不存在」，而不是读到一个空值。
	res, iss := condexpr.Eval(cc.Expr, scope, values)
	out := &ConditionOutput{Expr: cc.Expr, Reads: res.Reads}
	if iss != nil {
		out.Error = iss
		return Result{Step: StepOutput{Condition: out}}, &ExprError{Issue: *iss}
	}
	v := res.Value
	out.Result = &v
	port := PortNo
	if v {
		port = PortYes
	}
	return Result{Port: port, Step: StepOutput{Condition: out}}, nil
}
