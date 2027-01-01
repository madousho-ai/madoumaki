package blueprint

import (
	"context"

	"github.com/madousho-ai/madoumaki/internal/condexpr"
	"github.com/madousho-ai/madoumaki/internal/grants"
	"github.com/madousho-ai/madoumaki/internal/groups"
	"github.com/madousho-ai/madoumaki/internal/nodes"
)

type PortOption struct {
	Name     string
	Kind     string
	Type     string
	Required bool
}

type NodeKindOption struct {
	Kind      string
	Placement string
	Macro     bool
	RefPrefix string
	Ports     []PortOption
	Prefill   map[string]map[string]string
}

type VarOption struct {
	Name     string
	Type     string
	Nullable bool
}

type EventOption struct {
	Event         string
	Blocks        []string
	DefaultBlocks []string
	ConfigFields  []string
	Vars          []VarOption
	QuickItems    []QuickItemOption
}

type QuickItemOption struct {
	Key     string
	Expr    string
	Default bool
}

func quickItems(event string) []QuickItemOption {
	def := nodes.DefaultQuickConfig(event).Items
	out := []QuickItemOption{}
	for _, it := range nodes.QuickItems(event) {
		out = append(out, QuickItemOption{Key: it.Key, Expr: it.Expr, Default: def[it.Key]})
	}
	return out
}

type PresetOption struct {
	ID          int64
	DisplayName string
}

type LLMUpstreamOption struct {
	ID          int64
	Name        string
	Protocol    string
	AllowImages bool
	Usable      bool
	Reason      *string
	Presets     []PresetOption
}

type Limits struct {
	Nodes           int
	Questions       int
	Options         int
	Instructions    int
	Name            int
	Description     int
	Label           int
	LabelsPerNode   int
	LabelsPerRecord int
	Ref             int
	Expr            int
	MuteSeconds     int
	Template        int
	DeleteAfter     int
	Mentions        int
	DMRecipients    int
	NodeDescription int
	KVMaxWaitMin    int
	KVMaxWaitMax    int
	PlainInputs     int
	PlainInputName  int
	PlainInputHelp  int
	TextConst       int
	SwitchBranches  int
	FolderName      int
}

type EditorOptions struct {
	TypeShapes        []RefType
	SchemaVersion     int
	NodeKinds         []NodeKindOption
	Events            []EventOption
	PlatformUpstreams []LLMUpstreamOption
	GroupUpstreams    []LLMUpstreamOption
	TypeGroups        map[string][]string
	Limits            Limits
	ServiceKinds      []string
	ReservedRoots     []string
	PlainTypes        []string
	Grants            grants.Set
}

func portOptions(ps []nodes.Port) []PortOption {
	out := make([]PortOption, 0, len(ps))
	for _, p := range ps {
		out = append(out, PortOption{Name: p.Name, Kind: p.Kind, Type: p.Type, Required: p.Required})
	}
	return out
}

func eventVars(event string) []VarOption {
	out := []VarOption{}
	for _, v := range nodes.Events[event].Vars {
		out = append(out, VarOption{Name: v.Name, Type: v.Type, Nullable: v.Nullable})
	}
	return out
}

func typeGroups() map[string][]string {
	out := make(map[string][]string, len(nodes.TypeGroups))
	for k, v := range nodes.TypeGroups {
		out[k] = append([]string(nil), v...)
	}
	return out
}

func limits() Limits {
	return Limits{
		Nodes: nodes.MaxNodes, Questions: nodes.MaxQuestions, Options: nodes.MaxOptions,
		Instructions: nodes.MaxInstructions, Name: nodes.MaxName, Description: MaxDescription, Label: nodes.MaxName,
		LabelsPerNode: nodes.MaxLabelsPerNode, LabelsPerRecord: nodes.MaxLabelsPerRecord,
		Ref: nodes.MaxRef, Expr: condexpr.MaxLen,
		MuteSeconds: nodes.MaxMuteSeconds,
		Template:    condexpr.MaxTemplateLen, DeleteAfter: nodes.MaxDeleteAfter, Mentions: nodes.MaxMentions,
		DMRecipients: nodes.MaxDMRecipients, NodeDescription: nodes.MaxNodeDescription,
		KVMaxWaitMin: nodes.KVMaxWaitMin, KVMaxWaitMax: nodes.KVMaxWaitMax,
		// The start node checks a plain input's name with IdentProblem (MaxName) and its help with
		// ValidNodeDescription (MaxNodeDescription).
		PlainInputs: nodes.MaxPlainInputs, PlainInputName: nodes.MaxName, PlainInputHelp: nodes.MaxNodeDescription,
		TextConst: nodes.MaxTextConst, SwitchBranches: nodes.MaxSwitchBranches,
		FolderName: MaxFolderName,
	}
}

func eventOptions() []EventOption {
	out := []EventOption{}
	for _, ev := range nodes.EventOrder {
		info := nodes.Events[ev]
		out = append(out, EventOption{Event: ev, Blocks: info.Blocks, DefaultBlocks: info.DefaultBlocks, ConfigFields: append([]string(nil), info.Enrich...), Vars: eventVars(ev), QuickItems: quickItems(ev)})
	}
	return out
}

func nodeKindOptions() []NodeKindOption {
	out := []NodeKindOption{}
	for _, info := range nodes.Kinds() {
		o := NodeKindOption{Kind: info.Name, Placement: info.Placement, Macro: info.Macro, Prefill: info.Prefill, Ports: []PortOption{}}
		if k, ok := nodes.Get(info.Name); ok {
			o.RefPrefix, o.Ports = k.RefPrefix(), portOptions(k.Ports(nil))
		}
		out = append(out, o)
	}
	return out
}

func StaticOptions() *EditorOptions {
	return &EditorOptions{
		SchemaVersion:     GraphSchemaVersion,
		TypeShapes:        refTypes(),
		NodeKinds:         nodeKindOptions(),
		PlatformUpstreams: []LLMUpstreamOption{},
		GroupUpstreams:    []LLMUpstreamOption{},
		Events:            eventOptions(),
		TypeGroups:        typeGroups(),
		ServiceKinds:      append([]string(nil), groups.ServiceKinds...),
		ReservedRoots:     reservedRoots(),
		PlainTypes:        append([]string(nil), nodes.PlainTypes...),
		Limits:            limits(),
	}
}

func (s *Service) Options(ctx context.Context, groupID int64) (*EditorOptions, error) {
	out := StaticOptions()
	gs, err := s.grantsFor(ctx, groupID)
	if err != nil {
		return nil, err
	}
	out.Grants = gs
	if s.o.LLMUpstreams == nil {
		return out, nil
	}
	v, err := s.o.LLMUpstreams.ListForGroup(ctx, groupID)
	if err != nil {
		return nil, err
	}
	for _, p := range v.PlatformLLMUpstreams {
		o := LLMUpstreamOption{ID: p.ID, Name: p.Name, Protocol: p.Protocol, AllowImages: p.AllowImages, Usable: p.Usable, Reason: p.UnusableReason, Presets: []PresetOption{}}
		for _, m := range p.Presets {
			o.Presets = append(o.Presets, PresetOption{ID: m.ID, DisplayName: m.DisplayName})
		}
		out.PlatformUpstreams = append(out.PlatformUpstreams, o)
	}
	for _, g := range v.GroupLLMUpstreams {
		out.GroupUpstreams = append(out.GroupUpstreams, LLMUpstreamOption{ID: g.ID, Name: g.Name, Protocol: g.Protocol, AllowImages: g.AllowImages, Usable: g.Usable, Reason: g.UnusableReason})
	}
	return out, nil
}

func reservedRoots() []string {
	return []string{nodes.RootEvt, nodes.RootInput, nodes.RootRun}
}
