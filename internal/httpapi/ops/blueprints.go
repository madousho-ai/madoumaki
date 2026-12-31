package ops

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/madousho-ai/madoumaki/internal/authz"
	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/condexpr"
	"github.com/madousho-ai/madoumaki/internal/kv"
	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/records"
)

// workspaceMaxBody is set explicitly because huma's 1 MiB default is reached
// by a dozen changed blueprints with large decision nodes (research R14).
const workspaceMaxBody = 8 << 20

type BlueprintCommitRef struct {
	ID          int64     `json:"id"`
	CommittedBy RootRef   `json:"committed_by"`
	CreatedAt   time.Time `json:"created_at"`
	Changed     []string  `json:"changed" doc:"Keys of the blueprints this commit changed against its first parent, deleted ones included"`
}

type BlueprintFolderItem struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

type BlueprintPlainInput struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Type     string          `json:"type" enum:"message,participant,text,number,bool"`
	Required bool            `json:"required"`
	Default  json.RawMessage `json:"default,omitempty" required:"false"`
	Help     string          `json:"help"`
}

type BlueprintSignature struct {
	Event  string                `json:"event" doc:"Event kind of a sub blueprint's start node; empty for the main blueprint"`
	Inputs []BlueprintPlainInput `json:"inputs"`
}

type BlueprintItem struct {
	ID          int64              `json:"id" doc:"0 for the main blueprint of a group that never committed"`
	Key         string             `json:"key"`
	IsMain      bool               `json:"is_main"`
	Name        string             `json:"name"`
	Folder      *string            `json:"folder" nullable:"true" doc:"Folder key; null when not in a folder"`
	Signature   BlueprintSignature `json:"signature"`
	Description string             `json:"description"`
	DebugUntil  *time.Time         `json:"debug_until" nullable:"true" doc:"Debug mode is on while this is in the future"`
	Version     int                `json:"version" doc:"Version in the head commit; 0 for the main blueprint of a group that never committed"`
}

type BlueprintBypassBody struct {
	Bypass bool `json:"bypass" doc:"While true, the call node takes its out output without running the sub blueprint"`
}

type SetBlueprintBypassInput struct {
	GroupPathInput
	NodeID string `path:"node_id" maxLength:"16"`
	Body   BlueprintBypassBody
}

type BlueprintBypassOutput struct {
	Body BlueprintBypassBody
}

type MainBlueprintDisabledBody struct {
	Disabled bool `json:"disabled" doc:"While true, events are dropped at intake and queued tasks at dequeue; nothing is run later"`
}

type SetMainBlueprintDisabledInput struct {
	GroupPathInput
	Body MainBlueprintDisabledBody
}

type MainBlueprintDisabledOutput struct {
	Body MainBlueprintDisabledBody
}

type BlueprintList struct {
	Head                 *BlueprintCommitRef   `json:"head" required:"false" doc:"null until the group's first commit"`
	Folders              []BlueprintFolderItem `json:"folders"`
	Blueprints           []BlueprintItem       `json:"blueprints"`
	MainDisabled         bool                  `json:"main_disabled"`
	Bypasses             []string              `json:"bypasses" doc:"IDs of the call nodes in the head commit's main blueprint that are bypassed"`
	BlueprintCount       int                   `json:"blueprint_count" doc:"Sub blueprints in the head commit"`
	BlueprintLimit       int                   `json:"blueprint_limit" doc:"Max sub blueprints"`
	BlueprintLimitCustom bool                  `json:"blueprint_limit_custom"`
	FolderLimit          int                   `json:"folder_limit"`
}

type BlueprintListOutput struct{ Body BlueprintList }

type BlueprintProblem struct {
	Location string `json:"location"`
	Code     string `json:"code"`
	From     *int   `json:"from,omitempty" doc:"UTF-16 code unit offset in the condition expression"`
	To       *int   `json:"to,omitempty" doc:"Exclusive UTF-16 code unit offset in the condition expression"`
	Param    string `json:"param,omitempty"`
	Detail   string `json:"detail,omitempty" doc:"Original expr message, only for expr_other"`
}

type BlueprintIssues struct {
	Errors     []BlueprintProblem        `json:"errors"`
	Warnings   []BlueprintProblem        `json:"warnings"`
	NodeEvents map[string]string         `json:"node_events" doc:"Node ID to the event kind it runs under"`
	Scope      map[string]condexpr.Shape `json:"scope" doc:"Expression scope apart from evt: run, input in a sub blueprint, and the blueprint ref names"`
}

type BlueprintTurnedOff struct {
	NodeID string `json:"node_id"`
	Field  string `json:"field" enum:"references,public_pages,images,personal_channel,image_storage"`
}

type WorkspaceBlueprintBody struct {
	Name        string          `json:"name"`
	Folder      *string         `json:"folder" nullable:"true" doc:"Folder key; null when not in a folder"`
	Graph       blueprint.Graph `json:"graph"`
	Description *string         `json:"description,omitempty" required:"false" doc:"Only used when the commit creates the blueprint"`
	Bundle      *BundleRefBody  `json:"bundle,omitempty" required:"false" doc:"Where an imported blueprint came from; only used when the commit creates the blueprint"`
}

type BundleRefBody struct {
	ID  string `json:"id" maxLength:"64"`
	Key string `json:"key" maxLength:"64"`
}

// WorkspaceBody is the request body shared by check, dry run and commit (data-model §4.2).
type WorkspaceBody struct {
	Base       *int64                            `json:"base" nullable:"true" doc:"Commit the workspace started from; null before the group's first commit"`
	Blueprints map[string]WorkspaceBlueprintBody `json:"blueprints" doc:"Changed blueprints by key; the others are taken from base"`
	Deleted    []string                          `json:"deleted" doc:"Keys of deleted sub blueprints"`
	Folders    map[string]string                 `json:"folders" doc:"The whole folder table, key to name"`
}

func (w WorkspaceBody) toBlueprint() blueprint.WorkspaceBody {
	out := blueprint.WorkspaceBody{Base: w.Base, Deleted: w.Deleted, Folders: w.Folders, Blueprints: make(map[string]blueprint.WorkspaceBlueprint, len(w.Blueprints))}
	for k, b := range w.Blueprints {
		wb := blueprint.WorkspaceBlueprint{Name: b.Name, Graph: b.Graph, Description: b.Description}
		if b.Bundle != nil {
			wb.Bundle = &blueprint.BundleRef{ID: b.Bundle.ID, Key: b.Bundle.Key}
		}
		if b.Folder != nil {
			wb.Folder = *b.Folder
		}
		out.Blueprints[k] = wb
	}
	return out
}

func workspaceBody(w *blueprint.WorkspaceBody) *WorkspaceBody {
	if w == nil {
		return nil
	}
	out := &WorkspaceBody{Base: w.Base, Deleted: w.Deleted, Folders: w.Folders, Blueprints: make(map[string]WorkspaceBlueprintBody, len(w.Blueprints))}
	for k, b := range w.Blueprints {
		wb := WorkspaceBlueprintBody{Name: b.Name, Folder: folderPtr(b.Folder), Graph: b.Graph, Description: b.Description}
		if b.Bundle != nil {
			wb.Bundle = &BundleRefBody{ID: b.Bundle.ID, Key: b.Bundle.Key}
		}
		out.Blueprints[k] = wb
	}
	return out
}

type CheckBlueprintSetInput struct {
	GroupID int64 `path:"group_id"`
	Body    WorkspaceBody
}

type BlueprintCheck struct {
	Blueprints map[string]BlueprintIssues `json:"blueprints" doc:"Issues of each checked blueprint, by key"`
	Head       *BlueprintCommitRef        `json:"head" required:"false" doc:"null until the group's first commit"`
}

type BlueprintCheckOutput struct{ Body BlueprintCheck }

type BlueprintPathInput struct {
	GroupID     int64 `path:"group_id"`
	BlueprintID int64 `path:"blueprint_id"`
}

type UpdateBlueprintInput struct {
	GroupID     int64 `path:"group_id"`
	BlueprintID int64 `path:"blueprint_id"`
	Body        struct {
		Description *string `json:"description,omitempty" doc:"Empty string clears it"`
		Debug       *bool   `json:"debug,omitempty" doc:"true turns debug mode on for 24 hours from now; false turns it off"`
	}
}

type BlueprintPatched struct {
	ID          int64      `json:"id"`
	Key         string     `json:"key"`
	IsMain      bool       `json:"is_main"`
	Description string     `json:"description"`
	DebugUntil  *time.Time `json:"debug_until" nullable:"true"`
}

type BlueprintPatchedOutput struct{ Body BlueprintPatched }

type BlueprintTracePathInput struct {
	GroupID     int64  `path:"group_id"`
	BlueprintID int64  `path:"blueprint_id"`
	TraceID     string `path:"trace_id"`
}

type BlueprintTraceSummary struct {
	ID              string             `json:"id"`
	Task            string             `json:"task"`
	StartedAt       time.Time          `json:"started_at"`
	Outcome         string             `json:"outcome" enum:"ok,failed,expired,aborted"`
	KeptFor         string             `json:"kept_for" enum:"failed,debug,expired"`
	Edited          bool               `json:"edited"`
	Event           string             `json:"event" enum:"message,member_join,join_request"`
	Recorded        bool               `json:"recorded" doc:"true when the execution reached a record node"`
	FailedNode      *string            `json:"failed_node" nullable:"true"`
	FailedBlueprint *string            `json:"failed_blueprint" nullable:"true" doc:"Key of the blueprint failed_node is in"`
	Error           *records.StepError `json:"error" required:"false" doc:"null unless the execution failed; the failed step's error, or the trace-level error when no step failed"`
	QueuedMS        *int64             `json:"queued_ms,omitempty" required:"false" doc:"How long the task waited in the queue; absent for dry runs and older logs"`
}

type BlueprintTraceList struct {
	Items []BlueprintTraceSummary `json:"items"`
	Total int64                   `json:"total" doc:"Number of temporary execution logs kept for this blueprint across all pages"`
}

type ListBlueprintTracesInput struct {
	BlueprintPathInput
	PageNumberInput

	Event string `query:"event" required:"false" enum:"message,member_join,join_request" doc:"Only temporary execution logs of this event; total counts the matching ones"`
}

type BlueprintTrace struct {
	Trace records.Trace `json:"trace" doc:"Its blueprints come from getBlueprintCommit with trace.commit"`
}

type BlueprintGCPreview struct {
	Commits  int `json:"commits" doc:"Commits that are not the head, were superseded over 7 days ago and no execution record points at"`
	Versions int `json:"versions" doc:"Blueprint versions only those commits use, plus versions no commit uses"`
}

type BlueprintGCRun struct {
	Commits  int `json:"commits"`
	Versions int `json:"versions"`
}

type BlueprintTracesOutput struct{ Body BlueprintTraceList }
type BlueprintTraceOutput struct{ Body BlueprintTrace }
type BlueprintGCPreviewOutput struct{ Body BlueprintGCPreview }
type BlueprintGCRunOutput struct{ Body BlueprintGCRun }
type BlueprintOptionsOutput struct{ Body BlueprintOptions }

type BlueprintPort struct {
	Name     string `json:"name"`
	Kind     string `json:"kind" enum:"exec_in,exec_out,data_in,var"`
	Type     string `json:"type,omitempty" doc:"Only on data_in and var ports"`
	Required bool   `json:"required,omitempty"`
}

type BlueprintNodeKind struct {
	Kind      string                       `json:"kind"`
	Placement string                       `json:"placement" enum:"main,sub,both" doc:"Which blueprints the node kind may be placed in"`
	Macro     bool                         `json:"macro" doc:"Listed apart in the node panel as a macro node"`
	RefPrefix string                       `json:"ref_prefix"`
	Ports     []BlueprintPort              `json:"ports" doc:"Ports that do not depend on the node config"`
	Prefill   map[string]map[string]string `json:"prefill,omitempty" doc:"Event kind to data input to the reference filled in when the node is placed; a missing input is left empty"`
}

type BlueprintVar struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Nullable bool   `json:"nullable"`
}

type BlueprintEvent struct {
	Event         string               `json:"event" enum:"message,member_join,join_request"`
	Blocks        []string             `json:"blocks"`
	DefaultBlocks []string             `json:"default_blocks"`
	ConfigFields  []string             `json:"config_fields"`
	Vars          []BlueprintVar       `json:"vars"`
	QuickItems    []BlueprintQuickItem `json:"quick_items" doc:"Boxes of a quick condition on this event, in display order"`
}

type BlueprintQuickItem struct {
	Key     string `json:"key"`
	Expr    string `json:"expr" doc:"Equivalent condition expression shown in the inspector; the box itself is judged in Go"`
	Default bool   `json:"default" doc:"Ticked on a newly placed quick condition"`
}

type BlueprintPresetOption struct {
	ID          int64  `json:"id"`
	DisplayName string `json:"display_name"`
}

type BlueprintPlatformLLMUpstream struct {
	ID          int64                   `json:"id"`
	Name        string                  `json:"name"`
	Protocol    string                  `json:"protocol" enum:"jev,openai-compatible,anthropic-compatible,openrouter-llm,openrouter-decisions"`
	AllowImages bool                    `json:"allow_images"`
	Usable      bool                    `json:"usable"`
	Reason      *string                 `json:"reason" nullable:"true" doc:"llm_upstream_disabled, no_key, no_models or quota_zero; null when usable"`
	Presets     []BlueprintPresetOption `json:"presets"`
}

type BlueprintGroupLLMUpstream struct {
	ID          int64   `json:"id"`
	Name        string  `json:"name"`
	Protocol    string  `json:"protocol" enum:"jev,openai-compatible,anthropic-compatible,openrouter-llm,openrouter-decisions"`
	AllowImages bool    `json:"allow_images"`
	Usable      bool    `json:"usable"`
	Reason      *string `json:"reason" nullable:"true"`
}

type BlueprintLLMUpstreamOptions struct {
	Platform []BlueprintPlatformLLMUpstream `json:"platform"`
	Group    []BlueprintGroupLLMUpstream    `json:"group"`
}

type BlueprintLimits struct {
	Nodes           int `json:"nodes"`
	Questions       int `json:"questions"`
	Options         int `json:"options"`
	Instructions    int `json:"instructions"`
	Name            int `json:"name"`
	Description     int `json:"description" doc:"Max runes in a blueprint description"`
	Label           int `json:"label"`
	LabelsPerNode   int `json:"labels_per_node" doc:"Max labels in one add labels node"`
	LabelsPerRecord int `json:"labels_per_record" doc:"Max labels on one execution record"`
	Ref             int `json:"ref"`
	Expr            int `json:"expr"`
	MuteSeconds     int `json:"mute_seconds"`
	Template        int `json:"template" doc:"Max code points in a message template"`
	DeleteAfter     int `json:"delete_after" doc:"Max seconds before a sent message is deleted"`
	Mentions        int `json:"mentions"`
	DMRecipients    int `json:"dm_recipients"`
	NodeDescription int `json:"node_description" doc:"Max runes in a node description"`
	KVMaxWaitMin    int `json:"kv_max_wait_min" doc:"Min seconds a KV node may wait for its group KV store"`
	KVMaxWaitMax    int `json:"kv_max_wait_max" doc:"Max seconds a KV node may wait for its group KV store"`
	PlainInputs     int `json:"plain_inputs" doc:"Max plain inputs on a start node"`
	PlainInputName  int `json:"plain_input_name" doc:"Max runes in a plain input's name"`
	PlainInputHelp  int `json:"plain_input_help" doc:"Max runes in a plain input's help"`
	TextConst       int `json:"text_const" doc:"Max runes in a text constant: a text plain input's default or a value filled in on a call node"`
	SwitchBranches  int `json:"switch_branches" doc:"Max branches on a switch node, not counting else"`
	FolderName      int `json:"folder_name" doc:"Max runes in a folder name; the folder count limit is listBlueprints' folder_limit"`
}

type BlueprintOptions struct {
	SchemaVersion int                         `json:"schema_version" doc:"Graph document schema version the editor must write"`
	TypeShapes    []blueprint.RefType         `json:"type_shapes" doc:"Fields of each data type, for completing evt.x. paths; run is in a check result scope"`
	NodeKinds     []BlueprintNodeKind         `json:"node_kinds"`
	Events        []BlueprintEvent            `json:"events"`
	TypeGroups    map[string][]string         `json:"type_groups"`
	LLMUpstreams  BlueprintLLMUpstreamOptions `json:"llm_upstreams"`
	Limits        BlueprintLimits             `json:"limits"`
	ServiceKinds  []string                    `json:"service_kinds" doc:"Service message kinds, in display order"`
	ReservedRoots []string                    `json:"reserved_roots" doc:"Root names a blueprint ref name may not take"`
	PlainTypes    []string                    `json:"plain_types" doc:"Blueprint types a plain input may declare, in display order"`
	Grants        GrantSet                    `json:"grants" doc:"What this group is granted"`
}

func actorRef(a blueprint.Actor) RootRef {
	return RootRef{TelegramID: a.TelegramID, DisplayName: a.DisplayName}
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

func folderPtr(f string) *string {
	if f == "" {
		return nil
	}
	return &f
}

func commitRef(h *blueprint.HeadView) *BlueprintCommitRef {
	if h == nil {
		return nil
	}
	changed := h.Changed
	if changed == nil {
		changed = []string{}
	}
	return &BlueprintCommitRef{ID: h.ID, CommittedBy: actorRef(h.CommittedBy), CreatedAt: h.CreatedAt.UTC(), Changed: changed}
}

func folderItems(fs []blueprint.FolderView) []BlueprintFolderItem {
	out := make([]BlueprintFolderItem, len(fs))
	for i, f := range fs {
		out[i] = BlueprintFolderItem{Key: f.Key, Name: f.Name}
	}
	return out
}

func signature(s nodes.Signature) BlueprintSignature {
	out := BlueprintSignature{Event: s.Event, Inputs: make([]BlueprintPlainInput, len(s.Inputs))}
	for i, in := range s.Inputs {
		out.Inputs[i] = BlueprintPlainInput{ID: in.ID, Name: in.Name, Type: in.Type, Required: in.Required, Default: in.Default, Help: in.Help}
	}
	return out
}

func blueprintList(v *blueprint.ListView) BlueprintList {
	out := BlueprintList{
		Head: commitRef(v.Head), Folders: folderItems(v.Folders), Blueprints: make([]BlueprintItem, len(v.Blueprints)),
		MainDisabled: v.MainDisabled, Bypasses: v.Bypasses, BlueprintCount: v.BlueprintCount,
		BlueprintLimit: v.BlueprintLimit, BlueprintLimitCustom: v.BlueprintLimitCustom, FolderLimit: v.FolderLimit,
	}
	if out.Bypasses == nil {
		out.Bypasses = []string{}
	}
	for i, b := range v.Blueprints {
		out.Blueprints[i] = BlueprintItem{
			ID: b.ID, Key: b.Key, IsMain: b.IsMain, Name: b.Name, Folder: folderPtr(b.Folder), Signature: signature(b.Signature),
			Description: b.Description, DebugUntil: utcPtr(b.DebugUntil), Version: b.Version,
		}
	}
	return out
}

func warnings(ws []blueprint.Warning) []BlueprintProblem {
	out := make([]BlueprintProblem, len(ws))
	for i, w := range ws {
		out[i] = BlueprintProblem{Location: w.Location, Code: w.Code, From: w.From, To: w.To, Param: w.Param, Detail: w.Detail}
	}
	return out
}

func problems(fs []blueprint.FieldError) []BlueprintProblem {
	out := make([]BlueprintProblem, len(fs))
	for i, f := range fs {
		out[i] = BlueprintProblem{Location: f.Field, Code: f.Code, From: f.From, To: f.To, Param: f.Param, Detail: f.Detail}
	}
	return out
}

func issues(r blueprint.Result) map[string]BlueprintIssues {
	out := make(map[string]BlueprintIssues, len(r.Blueprints))
	for k, b := range r.Blueprints {
		bi := BlueprintIssues{Errors: problems(b.Errors), Warnings: warnings(b.Warnings), NodeEvents: b.NodeEvents, Scope: b.Vars}
		if bi.NodeEvents == nil {
			bi.NodeEvents = map[string]string{}
		}
		if bi.Scope == nil {
			bi.Scope = map[string]condexpr.Shape{}
		}
		out[k] = bi
	}
	return out
}

func turnedOff(m map[string][]blueprint.TurnedOff) map[string][]BlueprintTurnedOff {
	out := make(map[string][]BlueprintTurnedOff, len(m))
	for k, ts := range m {
		o := make([]BlueprintTurnedOff, len(ts))
		for i, t := range ts {
			o[i] = BlueprintTurnedOff{NodeID: t.NodeID, Field: t.Field}
		}
		out[k] = o
	}
	return out
}

func blueprintOptions(v *blueprint.EditorOptions) BlueprintOptions {
	out := BlueprintOptions{
		SchemaVersion: v.SchemaVersion,
		TypeShapes:    v.TypeShapes,
		NodeKinds:     make([]BlueprintNodeKind, len(v.NodeKinds)),
		Events:        make([]BlueprintEvent, len(v.Events)),
		LLMUpstreams: BlueprintLLMUpstreamOptions{
			Platform: make([]BlueprintPlatformLLMUpstream, len(v.PlatformUpstreams)),
			Group:    make([]BlueprintGroupLLMUpstream, len(v.GroupUpstreams)),
		},
		Limits: BlueprintLimits{
			Nodes: v.Limits.Nodes, Questions: v.Limits.Questions, Options: v.Limits.Options,
			Instructions: v.Limits.Instructions, Name: v.Limits.Name, Description: v.Limits.Description, Label: v.Limits.Label,
			LabelsPerNode: v.Limits.LabelsPerNode, LabelsPerRecord: v.Limits.LabelsPerRecord,
			Ref: v.Limits.Ref, Expr: v.Limits.Expr, MuteSeconds: v.Limits.MuteSeconds,
			Template: v.Limits.Template, DeleteAfter: v.Limits.DeleteAfter, Mentions: v.Limits.Mentions, DMRecipients: v.Limits.DMRecipients,
			NodeDescription: v.Limits.NodeDescription,
			KVMaxWaitMin:    v.Limits.KVMaxWaitMin, KVMaxWaitMax: v.Limits.KVMaxWaitMax,
			PlainInputs: v.Limits.PlainInputs, PlainInputName: v.Limits.PlainInputName, PlainInputHelp: v.Limits.PlainInputHelp,
			TextConst: v.Limits.TextConst, SwitchBranches: v.Limits.SwitchBranches, FolderName: v.Limits.FolderName,
		},
		TypeGroups:    v.TypeGroups,
		ServiceKinds:  v.ServiceKinds,
		ReservedRoots: v.ReservedRoots,
		PlainTypes:    v.PlainTypes,
	}
	for i, k := range v.NodeKinds {
		ps := make([]BlueprintPort, len(k.Ports))
		for j, p := range k.Ports {
			ps[j] = BlueprintPort{Name: p.Name, Kind: p.Kind, Type: p.Type, Required: p.Required}
		}
		out.NodeKinds[i] = BlueprintNodeKind{Kind: k.Kind, Placement: k.Placement, Macro: k.Macro, RefPrefix: k.RefPrefix, Prefill: k.Prefill, Ports: ps}
	}
	out.Grants = grantSet(v.Grants)
	for i, e := range v.Events {
		vs := make([]BlueprintVar, len(e.Vars))
		for j, x := range e.Vars {
			vs[j] = BlueprintVar{Name: x.Name, Type: x.Type, Nullable: x.Nullable}
		}
		qs := make([]BlueprintQuickItem, len(e.QuickItems))
		for j, q := range e.QuickItems {
			qs[j] = BlueprintQuickItem{Key: q.Key, Expr: q.Expr, Default: q.Default}
		}
		out.Events[i] = BlueprintEvent{Event: e.Event, Blocks: e.Blocks, DefaultBlocks: e.DefaultBlocks, ConfigFields: e.ConfigFields, Vars: vs, QuickItems: qs}
	}
	for i, p := range v.PlatformUpstreams {
		ps := make([]BlueprintPresetOption, len(p.Presets))
		for j, m := range p.Presets {
			ps[j] = BlueprintPresetOption{ID: m.ID, DisplayName: m.DisplayName}
		}
		out.LLMUpstreams.Platform[i] = BlueprintPlatformLLMUpstream{ID: p.ID, Name: p.Name, Protocol: p.Protocol, AllowImages: p.AllowImages, Usable: p.Usable, Reason: p.Reason, Presets: ps}
	}
	for i, g := range v.GroupUpstreams {
		out.LLMUpstreams.Group[i] = BlueprintGroupLLMUpstream{ID: g.ID, Name: g.Name, Protocol: g.Protocol, AllowImages: g.AllowImages, Usable: g.Usable, Reason: g.Reason}
	}
	return out
}

type QuotaFailureLLMUpstream struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type QuotaFailureItem struct {
	BlueprintID   int64                   `json:"blueprint_id"`
	BlueprintName string                  `json:"blueprint_name"`
	At            time.Time               `json:"at"`
	NodeID        string                  `json:"node_id"`
	NodeName      string                  `json:"node_name"`
	LLMUpstream   QuotaFailureLLMUpstream `json:"llm_upstream"`
	ResetAt       time.Time               `json:"reset_at"`
}

type QuotaFailuresOutput struct {
	Body struct {
		Items []QuotaFailureItem `json:"items"`
	}
}

type FailedTracesItem struct {
	BlueprintID int64 `json:"blueprint_id"`
	Count       int   `json:"count" doc:"Failed executions still in the blueprint's temporary execution logs"`
}

type FailedTracesOutput struct {
	Body struct {
		Items []FailedTracesItem `json:"items" doc:"Only blueprints with at least one failed execution"`
	}
}

func failedTraces(ctx context.Context, svc *blueprint.Service, recs *records.Service, groupID int64) (*FailedTracesOutput, error) {
	v, err := svc.List(ctx, groupID)
	if err != nil {
		return nil, mapErr(err)
	}
	var ids []int64
	for _, b := range v.Blueprints {
		if b.ID != 0 {
			ids = append(ids, b.ID)
		}
	}
	counts, err := recs.FailedTraceCounts(ctx, ids)
	if err != nil {
		return nil, mapErr(err)
	}
	out := &FailedTracesOutput{}
	out.Body.Items = []FailedTracesItem{}
	for _, id := range ids {
		if n := counts[id]; n > 0 {
			out.Body.Items = append(out.Body.Items, FailedTracesItem{BlueprintID: id, Count: n})
		}
	}
	return out, nil
}

func callerID(ctx context.Context) int64 {
	c, _ := Caller(ctx)
	return c.TelegramID
}

// RateLimiter is kv.Store's fixed window; nil lets every check through.
type RateLimiter interface {
	AllowKey(ctx context.Context, key string, limit int, window time.Duration) (bool, time.Duration, error)
}

// research R13: the editor sends one check at a time, so only a misbehaving client reaches this.
const (
	checkRateLimit  = 10
	checkRateWindow = 5 * time.Second
	reasonRateLimit = "rate_limited"
)

func RegisterBlueprints(api huma.API, svc *blueprint.Service, recs *records.Service, limiter RateLimiter) {
	errs := []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict, http.StatusUnprocessableEntity, http.StatusServiceUnavailable}
	op := func(id, method, path, summary string, status int, action string) huma.Operation {
		return Action(huma.Operation{
			OperationID: id, Method: method, Path: path, Summary: summary,
			Tags: []string{"blueprints"}, Errors: errs, DefaultStatus: status,
		}, action)
	}
	const base = "/api/groups/{group_id}/blueprints"

	huma.Register(api, op("listBlueprints", http.MethodGet, base, "List the blueprints in the group's head commit", 0, authz.ActionGroupBlueprintsView),
		func(ctx context.Context, in *GroupPathInput) (*BlueprintListOutput, error) {
			v, err := svc.List(ctx, grantedGroupID(ctx, in.GroupID))
			if err != nil {
				return nil, mapErr(err)
			}
			return &BlueprintListOutput{Body: blueprintList(v)}, nil
		})

	huma.Register(api, op("setMainBlueprintDisabled", http.MethodPut, "/api/groups/{group_id}/main-blueprint/disabled", "Disable or enable the main blueprint without a commit", 0, authz.ActionGroupBlueprintsManage),
		func(ctx context.Context, in *SetMainBlueprintDisabledInput) (*MainBlueprintDisabledOutput, error) {
			if err := svc.SetMainDisabled(ctx, grantedGroupID(ctx, in.GroupID), callerID(ctx), in.Body.Disabled); err != nil {
				return nil, mapErr(err)
			}
			return &MainBlueprintDisabledOutput{Body: MainBlueprintDisabledBody{Disabled: in.Body.Disabled}}, nil
		})

	huma.Register(api, op("setBlueprintBypass", http.MethodPut, "/api/groups/{group_id}/main-blueprint/nodes/{node_id}/bypass", "Bypass or stop bypassing a call node of the head commit's main blueprint, without a commit", 0, authz.ActionGroupBlueprintsManage),
		func(ctx context.Context, in *SetBlueprintBypassInput) (*BlueprintBypassOutput, error) {
			if err := svc.SetBypass(ctx, grantedGroupID(ctx, in.GroupID), in.NodeID, in.Body.Bypass, callerID(ctx)); err != nil {
				return nil, mapErr(err)
			}
			return &BlueprintBypassOutput{Body: BlueprintBypassBody{Bypass: in.Body.Bypass}}, nil
		})

	huma.Register(api, op("listQuotaFailures", http.MethodGet, "/api/groups/{group_id}/quota-failures", "List the blueprints whose decision node last failed because a platform LLM upstream's quota ran out, newest first", 0, authz.ActionGroupBlueprintsView),
		func(ctx context.Context, in *GroupPathInput) (*QuotaFailuresOutput, error) {
			fs, err := recs.GroupQuotaFailures(ctx, grantedGroupID(ctx, in.GroupID))
			if err != nil {
				return nil, mapErr(err)
			}
			out := &QuotaFailuresOutput{}
			out.Body.Items = make([]QuotaFailureItem, len(fs))
			for i, f := range fs {
				out.Body.Items[i] = QuotaFailureItem{
					BlueprintID: f.BlueprintID, BlueprintName: f.BlueprintName, At: f.At.UTC(), NodeID: f.NodeID, NodeName: f.NodeName,
					LLMUpstream: QuotaFailureLLMUpstream{ID: f.LLMUpstreamID, Name: f.LLMUpstreamName}, ResetAt: f.ResetAt.UTC(),
				}
			}
			return out, nil
		})

	huma.Register(api, op("listFailedTraces", http.MethodGet, "/api/groups/{group_id}/failed-traces", "Count each blueprint's failed executions in its temporary execution logs", 0, authz.ActionGroupBlueprintsView),
		func(ctx context.Context, in *GroupPathInput) (*FailedTracesOutput, error) {
			return failedTraces(ctx, svc, recs, grantedGroupID(ctx, in.GroupID))
		})

	huma.Register(api, op("updateBlueprint", http.MethodPatch, base+"/{blueprint_id}", "Update a blueprint's settings without a commit", 0, authz.ActionGroupBlueprintsManage),
		func(ctx context.Context, in *UpdateBlueprintInput) (*BlueprintPatchedOutput, error) {
			it, err := svc.Update(ctx, grantedGroupID(ctx, in.GroupID), in.BlueprintID, blueprint.Patch{Description: in.Body.Description, Debug: in.Body.Debug})
			if err != nil {
				return nil, mapErr(err)
			}
			return &BlueprintPatchedOutput{Body: BlueprintPatched{ID: it.ID, Key: it.Key, IsMain: it.IsMain, Description: it.Description, DebugUntil: utcPtr(it.DebugUntil)}}, nil
		})

	huma.Register(api, op("getBlueprintOptions", http.MethodGet, "/api/groups/{group_id}/blueprint-options", "Options for the blueprint editor", 0, authz.ActionGroupBlueprintsView),
		func(ctx context.Context, in *GroupPathInput) (*BlueprintOptionsOutput, error) {
			v, err := svc.Options(ctx, grantedGroupID(ctx, in.GroupID))
			if err != nil {
				return nil, mapErr(err)
			}
			return &BlueprintOptionsOutput{Body: blueprintOptions(v)}, nil
		})

	check := op("checkBlueprintSet", http.MethodPost, "/api/groups/{group_id}/blueprint-check", "Check a workspace without committing it", 0, authz.ActionGroupBlueprintsManage)
	check.Errors = append(slices.Clone(check.Errors), http.StatusGone, http.StatusRequestEntityTooLarge, http.StatusTooManyRequests)
	check.MaxBodyBytes = workspaceMaxBody
	huma.Register(api, check,
		func(ctx context.Context, in *CheckBlueprintSetInput) (*BlueprintCheckOutput, error) {
			gid := grantedGroupID(ctx, in.GroupID)
			if limiter != nil {
				// A Valkey error lets the check through: checking costs nothing, and refusing would stop editing.
				ok, retry, err := limiter.AllowKey(ctx, kv.CheckRateKey(gid, callerID(ctx)), checkRateLimit, checkRateWindow)
				if err == nil && !ok {
					return nil, tooMany("too many checks", retry, http.Header{"X-Madoumaki-Reason": {reasonRateLimit}})
				}
			}
			v, err := svc.Check(ctx, gid, in.Body.toBlueprint())
			if err != nil {
				return nil, mapErr(err)
			}
			return &BlueprintCheckOutput{Body: BlueprintCheck{Blueprints: issues(v.Result), Head: commitRef(v.Head)}}, nil
		})

	huma.Register(api, op("listBlueprintTraces", http.MethodGet, base+"/{blueprint_id}/traces", "List a blueprint's recent temporary execution logs, newest first", 0, authz.ActionGroupBlueprintsView),
		func(ctx context.Context, in *ListBlueprintTracesInput) (*BlueprintTracesOutput, error) {
			if _, err := svc.Get(ctx, grantedGroupID(ctx, in.GroupID), in.BlueprintID); err != nil {
				return nil, mapErr(err)
			}
			ts, total, err := recs.ListTraces(ctx, in.BlueprintID, in.Event, in.Offset(), in.Limit)
			if err != nil {
				return nil, mapErr(err)
			}
			out := &BlueprintTracesOutput{Body: BlueprintTraceList{Items: make([]BlueprintTraceSummary, len(ts)), Total: int64(total)}}
			for i, t := range ts {
				out.Body.Items[i] = BlueprintTraceSummary{
					ID: t.ID, Task: t.Task, StartedAt: t.StartedAt.UTC(), Outcome: t.Outcome, KeptFor: t.KeptFor, Event: t.Event, Edited: t.Edited, Recorded: t.Recorded,
					FailedNode: t.FailedNode, FailedBlueprint: t.FailedBlueprint, Error: t.Error, QueuedMS: t.QueuedMS,
				}
			}
			return out, nil
		})

	huma.Register(api, op("clearBlueprintTraces", http.MethodDelete, base+"/{blueprint_id}/traces", "Delete all of a blueprint's temporary execution logs", http.StatusNoContent, authz.ActionGroupBlueprintsManage),
		func(ctx context.Context, in *BlueprintPathInput) (*struct{}, error) {
			if _, err := svc.Get(ctx, grantedGroupID(ctx, in.GroupID), in.BlueprintID); err != nil {
				return nil, mapErr(err)
			}
			return nil, mapErr(recs.ClearTraces(ctx, in.BlueprintID))
		})

	huma.Register(api, op("getBlueprintTrace", http.MethodGet, base+"/{blueprint_id}/traces/{trace_id}", "Get a temporary execution log", 0, authz.ActionGroupBlueprintsView),
		func(ctx context.Context, in *BlueprintTracePathInput) (*BlueprintTraceOutput, error) {
			if _, err := svc.Get(ctx, grantedGroupID(ctx, in.GroupID), in.BlueprintID); err != nil {
				return nil, mapErr(err)
			}
			t, err := recs.GetTrace(ctx, in.BlueprintID, in.TraceID)
			if err != nil {
				return nil, mapErr(err)
			}
			return &BlueprintTraceOutput{Body: BlueprintTrace{Trace: *t}}, nil
		})

	const gc = "/api/groups/{group_id}/blueprint-gc"

	gcOp := func(id, method, summary string) huma.Operation {
		return op(id, method, gc, summary, 0, authz.ActionGroupBlueprintsGC)
	}

	huma.Register(api, gcOp("previewBlueprintGC", http.MethodGet, "Count the group's old commits, and the versions only they use, that can be deleted"),
		func(ctx context.Context, in *GroupPathInput) (*BlueprintGCPreviewOutput, error) {
			n, err := svc.PreviewGC(ctx, grantedGroupID(ctx, in.GroupID))
			if err != nil {
				return nil, mapErr(err)
			}
			return &BlueprintGCPreviewOutput{Body: BlueprintGCPreview{Commits: n.Commits, Versions: n.Versions}}, nil
		})

	huma.Register(api, gcOp("runBlueprintGC", http.MethodPost, "Delete the group's old commits, the versions no commit uses and the sub blueprints no commit names"),
		func(ctx context.Context, in *GroupPathInput) (*BlueprintGCRunOutput, error) {
			n, err := svc.RunGC(ctx, grantedGroupID(ctx, in.GroupID))
			if err != nil {
				return nil, mapErr(err)
			}
			return &BlueprintGCRunOutput{Body: BlueprintGCRun{Commits: n.Commits, Versions: n.Versions}}, nil
		})
}
