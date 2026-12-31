package blueprint

import (
	"encoding/json"

	"github.com/madousho-ai/madoumaki/internal/grants"
	"github.com/madousho-ai/madoumaki/internal/nodes"
)

type TurnedOff struct{ NodeID, Field string }

type sourceSwitch struct {
	item grants.Item
	on   func(*nodes.EventSourceConfig) *bool
}

var sourceSwitches = []sourceSwitch{
	{grants.References, func(c *nodes.EventSourceConfig) *bool { return &c.Enrich.References }},
	{grants.PublicPages, func(c *nodes.EventSourceConfig) *bool { return &c.Enrich.PublicPages }},
	{grants.Images, func(c *nodes.EventSourceConfig) *bool { return &c.Enrich.Images }},
	{grants.PersonalChannel, func(c *nodes.EventSourceConfig) *bool { return &c.Enrich.PersonalChannel }},
}

func granted(s grants.Set, it grants.Item) bool {
	switch it {
	case grants.References:
		return s.References
	case grants.PublicPages:
		return s.PublicPages
	case grants.Images:
		return s.Images
	case grants.PersonalChannel:
		return s.PersonalChannel
	case grants.ImageStorage:
		return s.ImageStorage
	}
	return false
}

func parsedSource(n GraphNode) (*nodes.EventSourceConfig, bool) {
	if n.Kind != nodes.KindEventSource {
		return nil, false
	}
	k, _ := nodes.Get(nodes.KindEventSource)
	c, errs := k.ParseConfig(n.Config)
	if len(errs) > 0 {
		return nil, false
	}
	sc, ok := c.(*nodes.EventSourceConfig)
	if !ok {
		return nil, false
	}
	// The event decides which enrich fields MarshalJSON writes; a source's ID is its event.
	sc.Event = n.ID
	return sc, true
}

func parsedRecord(n GraphNode) (*nodes.RecordSinkConfig, bool) {
	if n.Kind != nodes.KindRecordSink {
		return nil, false
	}
	k, _ := nodes.Get(nodes.KindRecordSink)
	c, errs := k.ParseConfig(n.Config)
	if len(errs) > 0 {
		return nil, false
	}
	rc, ok := c.(*nodes.RecordSinkConfig)
	return rc, ok
}

// TurnOff switches off, in the changed blueprints of s, the material
// enrichment and image storage switches the group has no Root grant for. It
// returns the switches it turned off, by blueprint key.
func TurnOff(s Set, gs grants.Set) (Set, map[string][]TurnedOff) {
	out := s
	out.Blueprints = make(map[string]SetBlueprint, len(s.Blueprints))
	off := map[string][]TurnedOff{}
	for k, b := range s.Blueprints {
		if b.VersionID == nil {
			var o []TurnedOff
			b.Graph, o = turnOffGraph(b.Graph, gs)
			if len(o) > 0 {
				off[k] = o
			}
		}
		out.Blueprints[k] = b
	}
	return out, off
}

func turnOffGraph(g Graph, s grants.Set) (Graph, []TurnedOff) {
	out := g
	out.Nodes = append([]GraphNode(nil), g.Nodes...)
	var off, records []TurnedOff
	for i, n := range out.Nodes {
		if rc, ok := parsedRecord(n); ok {
			if rc.ImageStorage == nodes.ImageStorageStored && !s.ImageStorage {
				records = append(records, TurnedOff{NodeID: n.ID, Field: string(grants.ImageStorage)})
				out.Nodes[i].Config = json.RawMessage(`{"image_storage":"` + nodes.ImageStorageMetadata + `"}`)
			}
			continue
		}
		sc, ok := parsedSource(n)
		if !ok {
			continue
		}
		changed := false
		for _, sw := range sourceSwitches {
			if p := sw.on(sc); *p && !granted(s, sw.item) {
				*p = false
				changed = true
				off = append(off, TurnedOff{NodeID: n.ID, Field: string(sw.item)})
			}
		}
		if !changed {
			continue
		}
		b, err := json.Marshal(sc)
		if err != nil {
			continue
		}
		out.Nodes[i].Config = b
	}
	return out, append(off, records...)
}
