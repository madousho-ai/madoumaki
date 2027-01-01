package nodes

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/madousho-ai/madoumaki/internal/actions"
	"github.com/madousho-ai/madoumaki/internal/condexpr"
	"github.com/madousho-ai/madoumaki/internal/groupkv"
	"github.com/madousho-ai/madoumaki/internal/llmclient"
	"github.com/madousho-ai/madoumaki/internal/llmupstreams"
	"github.com/madousho-ai/madoumaki/internal/material"
)

const (
	MaxNodes        = 50
	MaxQuestions    = 20
	MinOptions      = 2
	MaxOptions      = llmclient.MaxOptions
	MaxInstructions = 1000
	MaxName         = 32
	MaxRef          = 32

	MaxNodeDescription = 120
)

const (
	KindEventSource    = "event_source"
	KindStart          = "start"
	KindCallBlueprint  = "call_blueprint"
	KindSwitch         = "switch"
	KindQuickCondition = "quick_condition"
	KindDecision       = "decision"
	KindRecordSink     = "record_sink"
	KindCondition      = "condition"
	KindAddLabels      = "add_labels"
	KindKVRead         = "kv_read"
	KindKVWrite        = "kv_write"

	// KindStop is the stop node of a sub blueprint: reaching it ends the whole
	// execution normally, so nothing after the calling node runs. The old terminal
	// node used the same name to end the blueprint folder; the name was kept on
	// purpose, so a "stop" in old data, docs or traces does not mean what it means here.
	KindStop = "stop"
)

const (
	PlacementMain = "main"
	PlacementSub  = "sub"
	PlacementBoth = "both"
)

const (
	PortIn       = "in"
	PortOut      = "out"
	PortYes      = "yes"
	PortNo       = "no"
	PortMaterial = "material"
	PortSubject  = "subject"
)

const (
	PortExecIn  = "exec_in"
	PortExecOut = "exec_out"
	PortDataIn  = "data_in"
)

const (
	TypeMessage     = "message"
	TypeMemberJoin  = "member_join"
	TypeJoinRequest = "join_request"
	TypeParticipant = "participant"
	TypeDecision    = "decision"
	TypeEvent       = "event"
	TypeKV          = "kv"
	TypeText        = "text"
	TypeNumber      = "number"
	TypeBool        = "bool"
)

const (
	VarMessage      = "message"
	VarSender       = "sender"
	VarReplyMessage = "reply_message"
	VarReplySender  = "reply_sender"
	VarMemberJoin   = "member_join"
	VarMember       = "member"
	VarInviter      = "inviter"
	VarJoinRequest  = "join_request"
	VarApplicant    = "applicant"
)

const (
	CodeRequired         = "required"
	CodeTooLong          = "too_long"
	CodeTooMany          = "too_many"
	CodeInvalidChars     = "invalid_chars"
	CodeDuplicate        = "duplicate"
	CodeOutOfRange       = "out_of_range"
	CodeNotApplicable    = "not_applicable"
	CodeNotObject        = "not_object"
	CodeUnknownValue     = "unknown_value"
	CodeMaterialMismatch = "material_mismatch"
)

type Config any

type FieldError struct {
	Path   string
	Code   string
	From   *int
	To     *int
	Param  string
	Detail string
}

type Port struct {
	Name     string
	Kind     string
	Type     string
	Required bool
}

type Value any

type MessageValue struct {
	Message *material.Message
	Current bool
}

// AddedByAdmin is looked up only when an expression reads it, like ParticipantValue.IsAdmin.
type JoinValue struct {
	Join         *material.Join
	AddedByAdmin bool
	AdminLooked  bool
}

type JoinRequestValue struct {
	JoinRequest *material.JoinRequest
}

type ParticipantValue struct {
	ID        int64
	Name      string
	Username  string
	IsBot     bool
	IsPremium bool
	IsChannel bool
	Bio       *string

	PersonalChannel *PersonalChannel
	ChannelLooked   bool

	IsAdmin     bool
	AdminLooked bool
}

type PersonalChannel struct {
	ID          int64
	Title       string
	Username    string
	Subscribers int64
	Description string
}

type DecisionValue struct {
	Protocol  string
	Questions []Question
	Answers   map[string]llmclient.Answer
}

type Result struct {
	Port string
	// Stop ends the whole execution normally, from whichever frame (research R8).
	Stop bool
	Var  Value
	Step StepOutput
}

type Warning struct {
	Code string
}

type Checker interface {
	Check(ctx context.Context, groupID int64, ref llmupstreams.LLMUpstreamRef, m llmupstreams.ModelChoice) (llmupstreams.NodeCheck, error)
}

type ProfileLookup struct {
	Data      *material.Profile
	Status    string
	FromCache bool
	FetchedAt time.Time
}

type Env interface {
	Snapshot() material.Snapshot
	Profile(ctx context.Context, target int64) ProfileLookup
	PersonalChannel(ctx context.Context, p ParticipantValue) *PersonalChannel
	Enrich(ctx context.Context, snap material.Snapshot, blocks []string, ref llmupstreams.LLMUpstreamRef) Enriched
	Invoke(ctx context.Context, req llmupstreams.InvokeRequest) (llmupstreams.InvokeResult, error)
	TaskID() string
	GroupID() int64
	Act(ctx context.Context, req actions.Request) actions.Result
	Group() GroupInfo
	Admins(ctx context.Context) ([]Admin, error)
	Deleted(messageID int) bool
	RecordURL() string
	KV(ctx context.Context, req KVRequest) (KVOutcome, error)
	RunAt() int64
	// Frame is the graph the running node belongs to; condition expressions
	// and text templates read evt, input and blueprint variables from it.
	Frame() Frame
}

type KVRequest struct {
	Cmd     groupkv.Command
	Args    [][]byte
	MaxWait time.Duration
}

type KVOutcome struct {
	Result groupkv.Result
	Waited time.Duration
	DryRun bool
}

type Enriched struct {
	Extra    material.Extra
	Missing  []Missing
	Images   []llmclient.Image
	Used     map[string]string
	NoImages string
}

const ReasonLLMUpstreamDisallowsImages = "llm_upstream_disallows_images"

type ImagesOutput struct {
	Sent   []SentImage
	Reason string
}

type SentImage struct {
	Ref   string
	Image string
}

type GroupInfo struct {
	ID     int64
	ChatID int64
	Type   string
	Title  string
}

type Admin struct {
	TgID     int64
	Name     string
	Username string
	Type     string
	Language string
}

type ActionError struct {
	Reason string
	Raw    string
}

func (e *ActionError) Error() string { return "nodes: action failed: " + e.Reason }

type StepOutput struct {
	Decision  *DecisionOutput
	Condition *ConditionOutput
	Action    *ActionTrace
	Images    *ImagesOutput
	Labels    []string
	KV        *KVTrace
	Quick     *QuickOutput
	Switch    *SwitchOutput

	RecordSubject string
	// The subject was filled but read nil (evt.reply_message with no reply): the node keeps the earlier
	// subject instead of failing (contracts/execution.md §2.2).
	RecordSubjectMissing bool
}

type ActionTrace struct {
	Action      string
	Result      string
	Reason      string
	Raw         string
	Effective   string
	Target      *actions.Target
	MessageID   *int
	Seconds     *int
	Text        string
	Truncated   bool
	Reads       []condexpr.Read
	Error       *condexpr.Issue
	Mentions    []actions.Mention
	ReplyTo     *int
	DeleteAfter *int
	Recipients  []actions.RecipientResult
	Attempts    []actions.Attempt
}

type DecisionOutput struct {
	LLMUpstream       llmupstreams.LLMUpstreamRef
	LLMUpstreamName   string
	Model             string
	KeyType           string
	Requests          int
	InputTokens       *int64
	OutputTokens      *int64
	Duration          time.Duration
	Material          json.RawMessage
	Response          json.RawMessage
	ResponseTruncated bool
	Answers           map[string]llmclient.Answer
	Missing           []Missing
	Attempts          []llmupstreams.Attempt
	QuotaResetAt      *time.Time
}

type Missing struct {
	Kind   string
	Status string
}

type Kind interface {
	Name() string
	RefPrefix() string
	ParseConfig(raw json.RawMessage) (Config, []FieldError)
	Bind(c Config, ctx ParseContext) []FieldError
	Ports(c Config) []Port
	AcceptsNil() bool
	Shape(c Config, protocol string) (condexpr.Shape, bool)
	Warnings(ctx context.Context, chk Checker, groupID int64, c Config) []Warning
	Run(ctx context.Context, env Env, c Config, in map[string]Value) (Result, error)
}

type KindInfo struct {
	Name      string
	Placement string
	Macro     bool
	// Event kind → data input → reference path the editor fills in when the
	// node is dropped. A missing key means "leave empty"; never store "",
	// the editor would write {"ref": ""} and Bind rejects it.
	Prefill map[string]map[string]string
	impl    Kind
}

func evtRef(v string) string { return RootEvt + "." + v }

var participantPrefill = map[string]map[string]string{
	EventMessage:     {PortParticipant: evtRef(VarSender)},
	EventMemberJoin:  {PortParticipant: evtRef(VarMember)},
	EventJoinRequest: {PortParticipant: evtRef(VarApplicant)},
}

var joinRequestPrefill = map[string]map[string]string{
	EventJoinRequest: {PortJoinRequest: evtRef(VarJoinRequest)},
}

var table = []KindInfo{
	{Name: KindEventSource, Placement: PlacementMain, impl: eventSource{}},
	{Name: KindStart, Placement: PlacementSub, impl: start{}},
	{Name: KindCallBlueprint, Placement: PlacementMain, impl: callBlueprint{}},
	{Name: KindStop, Placement: PlacementSub, impl: stop{}},
	{Name: KindSwitch, Placement: PlacementBoth, Macro: true, impl: switchNode{}},
	{Name: KindQuickCondition, Placement: PlacementBoth, Macro: true, impl: quickCondition{}},
	{Name: KindCondition, Placement: PlacementBoth, impl: condition{}},
	{Name: KindDecision, Placement: PlacementBoth, impl: decision{}, Prefill: map[string]map[string]string{
		EventMessage:     {PortMaterial: evtRef(VarMessage)},
		EventMemberJoin:  {PortMaterial: evtRef(VarMemberJoin)},
		EventJoinRequest: {PortMaterial: evtRef(VarJoinRequest)},
	}},
	{Name: KindRecordSink, Placement: PlacementBoth, impl: recordSink{}},
	{Name: KindAddLabels, Placement: PlacementBoth, impl: addLabels{}},
	{Name: KindDeleteMessage, Placement: PlacementBoth, impl: actionNode{kind: KindDeleteMessage, input: PortMessage, typ: TypeMessage}, Prefill: map[string]map[string]string{EventMessage: {PortMessage: evtRef(VarMessage)}}},
	{Name: KindKick, Placement: PlacementBoth, impl: actionNode{kind: KindKick, input: PortParticipant, typ: TypeParticipant}, Prefill: participantPrefill},
	{Name: KindBan, Placement: PlacementBoth, impl: actionNode{kind: KindBan, input: PortParticipant, typ: TypeParticipant}, Prefill: participantPrefill},
	{Name: KindMute, Placement: PlacementBoth, impl: actionNode{kind: KindMute, input: PortParticipant, typ: TypeParticipant}, Prefill: participantPrefill},
	{Name: KindApproveJoinRequest, Placement: PlacementBoth, impl: actionNode{kind: KindApproveJoinRequest, input: PortJoinRequest, typ: TypeJoinRequest}, Prefill: joinRequestPrefill},
	{Name: KindDeclineJoinRequest, Placement: PlacementBoth, impl: actionNode{kind: KindDeclineJoinRequest, input: PortJoinRequest, typ: TypeJoinRequest}, Prefill: joinRequestPrefill},
	{Name: KindSendMessage, Placement: PlacementBoth, impl: sendMessage{}},
	{Name: KindDMAdmins, Placement: PlacementBoth, impl: dmAdmins{}},
	{Name: KindKVRead, Placement: PlacementBoth, impl: kvNode{kind: KindKVRead}},
	{Name: KindKVWrite, Placement: PlacementBoth, impl: kvNode{kind: KindKVWrite, write: true}},
}

func Kinds() []KindInfo {
	return append([]KindInfo(nil), table...)
}

func Info(name string) (KindInfo, bool) {
	for _, r := range table {
		if r.Name == name {
			return r, true
		}
	}
	return KindInfo{}, false
}

func (i KindInfo) Allowed(inSub bool) bool {
	switch i.Placement {
	case PlacementMain:
		return !inSub
	case PlacementSub:
		return inSub
	}
	return true
}

func ValidNodeDescription(s string) string {
	switch {
	case !utf8.ValidString(s):
		return CodeInvalidChars
	case utf8.RuneCountInString(s) > MaxNodeDescription:
		return CodeTooLong
	}
	if strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return CodeInvalidChars
	}
	return ""
}

type Exporter interface {
	ExportConfig(raw json.RawMessage) (json.RawMessage, error)
}

func ExportConfig(kind string, raw json.RawMessage) (json.RawMessage, error) {
	k, ok := Get(kind)
	if !ok {
		return raw, nil
	}
	e, ok := k.(Exporter)
	if !ok {
		return raw, nil
	}
	return e.ExportConfig(raw)
}

func rawObject(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '{' {
		return nil, false
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(t, &m); err != nil || m == nil {
		return nil, false
	}
	return m, true
}

func encodeObject(m map[string]json.RawMessage) (json.RawMessage, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(m); err != nil {
		return nil, err
	}
	return json.RawMessage(bytes.TrimRight(b.Bytes(), "\n")), nil
}

func All() []Kind {
	var out []Kind
	for _, r := range table {
		out = append(out, r.impl)
	}
	return out
}

func Get(name string) (Kind, bool) {
	if r, ok := Info(name); ok {
		return r.impl, true
	}
	return nil, false
}
