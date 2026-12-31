package nodes

import "encoding/json"

// ParseContext is what binding a node needs from outside the node: the event
// kind reaching it (derived from the execution lines, never stored), the
// plain inputs of the sub blueprint it sits in, and the signatures of the sub
// blueprints the main blueprint may call. The blueprint package computes it;
// nodes must not import blueprint.
type ParseContext struct {
	Event   string
	Inputs  []PlainInput
	Callees map[string]Signature
	InSub   bool
}

type PlainInput struct {
	ID       string
	Name     string
	Type     string
	Required bool
	Default  json.RawMessage
	Help     string
}

type Signature struct {
	Event  string
	Inputs []PlainInput
}

func (c ParseContext) input(name string) (PlainInput, bool) {
	for _, in := range c.Inputs {
		if in.Name == name {
			return in, true
		}
	}
	return PlainInput{}, false
}
