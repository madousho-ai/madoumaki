package nodes

import (
	"context"
	"encoding/json"

	"github.com/madousho-ai/madoumaki/internal/condexpr"
)

type StopConfig struct{}

func (StopConfig) MarshalJSON() ([]byte, error) { return []byte(`{}`), nil }

type stop struct{}

func (stop) Name() string { return KindStop }

func (stop) RefPrefix() string { return "s" }

func (stop) ParseConfig(raw json.RawMessage) (Config, []FieldError) {
	if isNull(raw) {
		return &StopConfig{}, nil
	}
	var errs []FieldError
	o, ok := parseObj(raw, "", &errs)
	if !ok {
		return nil, errs
	}
	o.finish()
	if len(errs) > 0 {
		return nil, errs
	}
	return &StopConfig{}, nil
}

func (stop) Bind(Config, ParseContext) []FieldError { return nil }

func (stop) Ports(Config) []Port {
	return []Port{{Name: PortIn, Kind: PortExecIn, Required: true}}
}

func (stop) AcceptsNil() bool { return false }

func (stop) Shape(Config, string) (condexpr.Shape, bool) { return condexpr.Shape{}, false }

func (stop) Warnings(context.Context, Checker, int64, Config) []Warning { return nil }

func (stop) Run(context.Context, Env, Config, map[string]Value) (Result, error) {
	return Result{Stop: true}, nil
}
