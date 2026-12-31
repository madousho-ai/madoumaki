package nodes

import (
	"bytes"
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"unicode/utf8"

	"github.com/madousho-ai/madoumaki/internal/condexpr"
)

const (
	MaxPlainInputs = 20
	// MaxTextConst bounds a text constant (a text plain input's default or a
	// value filled in on a call node); it is spliced into templates, so it
	// shares the template limit.
	MaxTextConst = condexpr.MaxTemplateLen
)

// PlainTypes are the blueprint types a plain input may declare; only the last
// three are constants and may have a default.
var PlainTypes = []string{TypeMessage, TypeParticipant, TypeText, TypeNumber, TypeBool}

// Same rule as a graph node ID: call nodes store their inputs by plain input ID.
var plainInputIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

type StartConfig struct {
	Event  string
	Inputs []PlainInput
	Enrich Enrich
}

func DefaultStartConfig() StartConfig {
	return StartConfig{Event: EventMessage, Inputs: []PlainInput{}}
}

func (c *StartConfig) Signature() Signature {
	return Signature{Event: c.Event, Inputs: append([]PlainInput(nil), c.Inputs...)}
}

type plainInputJSON struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Type     string          `json:"type"`
	Required bool            `json:"required"`
	Default  json.RawMessage `json:"default,omitempty"`
	Help     string          `json:"help"`
}

func (c StartConfig) MarshalJSON() ([]byte, error) {
	ins := make([]plainInputJSON, len(c.Inputs))
	for i, p := range c.Inputs {
		ins[i] = plainInputJSON{ID: p.ID, Name: p.Name, Type: p.Type, Required: p.Required, Default: p.Default, Help: p.Help}
	}
	enrich, err := enrichJSON(c.Event, c.Enrich)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(struct {
		Event  string           `json:"event"`
		Inputs []plainInputJSON `json:"inputs"`
		Enrich json.RawMessage  `json:"enrich"`
	}{c.Event, ins, json.RawMessage(enrich)}); err != nil {
		return nil, err
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}

type start struct{}

func (start) Name() string { return KindStart }

func (start) RefPrefix() string { return "start" }

func (start) ParseConfig(raw json.RawMessage) (Config, []FieldError) {
	var errs []FieldError
	o, ok := parseObj(raw, "", &errs)
	if !ok {
		return nil, errs
	}
	c := StartConfig{Inputs: []PlainInput{}}
	if ev, ok := o.str("event"); ok {
		if slices.Contains(EventOrder, ev) {
			c.Event = ev
		} else {
			o.fail("event", CodeUnknownValue)
		}
	}
	if raw, ok := o.get("inputs"); ok && !isNull(raw) {
		c.Inputs = parsePlainInputs(o)
	}
	c.Enrich = parseEnrich(o, "enrich")
	o.finish()
	if len(errs) > 0 {
		return nil, errs
	}
	return &c, nil
}

func parsePlainInputs(o *obj) []PlainInput {
	items, ok := o.array("inputs")
	if !ok {
		return nil
	}
	if len(items) > MaxPlainInputs {
		o.fail("inputs", CodeTooMany)
		return nil
	}
	out := make([]PlainInput, 0, len(items))
	ids, names := map[string]bool{}, map[string]bool{}
	for i, raw := range items {
		it, ok := parseObj(raw, join(o.path, join("inputs", idx(i))), o.errs)
		if !ok {
			continue
		}
		var p PlainInput
		if id, ok := it.str("id"); ok {
			switch {
			case !plainInputIDRe.MatchString(id):
				it.fail("id", CodeInvalidChars)
			case ids[id]:
				it.fail("id", CodeDuplicate)
			}
			ids[id], p.ID = true, id
		}
		if name, ok := it.str("name"); ok {
			// The name is the segment after input. in expressions and reference paths.
			if code := IdentProblem(name); code != "" {
				it.fail("name", code)
			} else if names[name] {
				it.fail("name", CodeDuplicate)
			}
			names[name], p.Name = true, name
		}
		if typ, ok := it.str("type"); ok {
			if slices.Contains(PlainTypes, typ) {
				p.Type = typ
			} else {
				it.fail("type", CodeUnknownValue)
			}
		}
		p.Required = it.optBool("required")
		if d, ok := it.get("default"); ok && !isNull(d) {
			switch {
			case p.Type == "":
			case !constType(p.Type):
				it.fail("default", CodeNotApplicable)
			default:
				if code := constProblem(p.Type, d); code != "" {
					it.fail("default", code)
				} else {
					p.Default = append(json.RawMessage(nil), bytes.TrimSpace(d)...)
				}
			}
		}
		if h, ok := it.get("help"); ok && !isNull(h) {
			if s, ok := it.str("help"); ok {
				if code := ValidNodeDescription(s); code != "" {
					it.fail("help", code)
				}
				p.Help = s
			}
		}
		it.finish()
		out = append(out, p)
	}
	return out
}

// constProblem checks a constant for a text, number or bool plain input.
func constProblem(typ string, raw json.RawMessage) string {
	if !checkConst(typ, raw) {
		return CodeUnknownValue
	}
	if typ == TypeText {
		var s string
		_ = json.Unmarshal(raw, &s)
		if !utf8.ValidString(s) {
			return CodeInvalidChars
		}
		if utf8.RuneCountInString(s) > MaxTextConst {
			return CodeTooLong
		}
	}
	return ""
}

func (start) Bind(c Config, ctx ParseContext) []FieldError {
	sc, ok := c.(*StartConfig)
	if !ok || sc == nil {
		return nil
	}
	// The start node declares its event; the parse context's event is derived from it.
	return bindEnrich(sc.Enrich, sc.Event, "enrich")
}

func (start) Ports(Config) []Port {
	return []Port{{Name: PortOut, Kind: PortExecOut}}
}

func (start) AcceptsNil() bool { return false }

func (start) Shape(Config, string) (condexpr.Shape, bool) { return condexpr.Shape{}, false }

func (start) Warnings(context.Context, Checker, int64, Config) []Warning { return nil }

func (start) Run(context.Context, Env, Config, map[string]Value) (Result, error) {
	return Result{Port: PortOut}, nil
}
