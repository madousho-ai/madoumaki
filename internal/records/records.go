package records

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"

	"github.com/madousho-ai/madoumaki/internal/kv"
	"github.com/madousho-ai/madoumaki/internal/llmclient"
	"github.com/madousho-ai/madoumaki/internal/material"
	"github.com/madousho-ai/madoumaki/internal/store"
)

const TraceVersion = 4

const (
	OutcomeOK      = "ok"
	OutcomeFailed  = "failed"
	OutcomeExpired = "expired"
	// Task timeout or service bot changed mid-execution: not a node failure, so a call node never takes its failed output.
	OutcomeAborted = "aborted"

	StatusOK     = "ok"
	StatusFailed = "failed"

	StatusOverBudget  = "over_budget"
	StatusUnsupported = "unsupported"

	SourceCache   = "cache"
	SourceFetched = "fetched"
	SourceTask    = "task"
	SourceSample  = "sample"

	KeptForFailed  = "failed"
	KeptForDebug   = "debug"
	KeptForExpired = "expired"

	TriggerAuto   = "auto"
	TriggerDryRun = "dry_run"

	StopWouldStop = "would_stop"
)

const (
	ExcerptRunes    = 100
	SummaryMaxBytes = 2048
)

type Trace struct {
	V       int    `json:"v"`
	Task    string `json:"task"`
	GroupID int64  `json:"group_id"`
	// Null only in a dry run of a workspace that has no base commit.
	Commit     *int64            `json:"commit"`
	Event      string            `json:"event"`
	Trigger    string            `json:"trigger" enum:"auto,dry_run"`
	Edited     bool              `json:"edited"`
	EditDate   *time.Time        `json:"edit_date"`
	StartedAt  time.Time         `json:"started_at"`
	DurationMS int64             `json:"duration_ms"`
	Snapshot   material.Snapshot `json:"snapshot"`
	Labels     []string          `json:"labels"`
	Recorded   []RecordedAt      `json:"recorded"`
	Subject    string            `json:"subject,omitempty" enum:"event,reply" doc:"Which message in the snapshot the record is about; absent means the event itself"`
	ImageStore *ImageStorage     `json:"image_store,omitempty"`
	Images     []ImageEntry      `json:"images,omitempty"`
	Profiles   []ProfileUse      `json:"profiles"`
	Outcome    string            `json:"outcome"`
	Error      *StepError        `json:"error,omitempty"`
	DryRun     bool              `json:"dry_run"`
	Workspace  bool              `json:"workspace"`
	KeptFor    string            `json:"kept_for,omitempty"`
	QueuedMS   *int64            `json:"queued_ms,omitempty"`
	Bot        *TraceBot         `json:"bot,omitempty"`
	Main       Frame             `json:"main"`
}

type RecordedAt struct {
	Blueprint string `json:"blueprint" doc:"Blueprint key"`
	Node      string `json:"node"`
}

type FrameBlueprint struct {
	ID      int64  `json:"id"`
	Key     string `json:"key"`
	Name    string `json:"name"`
	Version int    `json:"version"`
}

type Frame struct {
	Blueprint FrameBlueprint      `json:"blueprint"`
	Inputs    map[string]InputGot `json:"inputs,omitempty"`
	Enrich    *Enrichment         `json:"enrich,omitempty"`
	Steps     []Step              `json:"steps"`
}

// StepInput mirrors nodes.InputTrace; records cannot import nodes (nodes depends on packages that
// report into records).
type StepInput struct {
	Ref   string          `json:"ref,omitempty"`
	Const json.RawMessage `json:"const,omitempty"`
	Got   InputGot        `json:"got"`
}

type InputGot struct {
	Snapshot string `json:"snapshot,omitempty"`
	Nil      bool   `json:"nil,omitempty"`
	Value    any    `json:"value,omitempty"`
}

// PortFailed mirrors nodes.PortFailed (records cannot import nodes): a call step on it caught its callee's failure.
const PortFailed = "failed"

const (
	CallReturned = "returned"
	CallStopped  = "stopped"
	CallFailed   = "failed"
	CallBypassed = "bypassed"
	// The execution aborted inside the callee; the call node took neither output.
	CallAborted = "aborted"
)

type Call struct {
	End   string `json:"end" enum:"returned,stopped,failed,bypassed,aborted"`
	Frame *Frame `json:"frame,omitempty"`
}

// Walk visits every step of every frame in execution order: a call step comes before the steps of
// the frame it called.
func Walk(t Trace, fn func(bp FrameBlueprint, st Step)) {
	walkFrame(t.Main, fn)
}

func walkFrame(f Frame, fn func(FrameBlueprint, Step)) {
	for _, st := range f.Steps {
		fn(f.Blueprint, st)
		if st.Call != nil && st.Call.Frame != nil {
			walkFrame(*st.Call.Frame, fn)
		}
	}
}

func frames(f Frame, fn func(Frame)) {
	fn(f)
	for _, st := range f.Steps {
		if st.Call != nil && st.Call.Frame != nil {
			frames(*st.Call.Frame, fn)
		}
	}
}

type TraceBot struct {
	ID        int64  `json:"id"`
	OwnerTgID *int64 `json:"owner_tg_id,omitempty"`
}

const (
	EnrichmentOn         = "on"
	EnrichmentOff        = "off"
	EnrichmentNotGranted = "not_granted"
)

type Enrichment struct {
	References      string `json:"references" enum:"on,off,not_granted"`
	PublicPages     string `json:"public_pages" enum:"on,off,not_granted"`
	Images          string `json:"images" enum:"on,off,not_granted"`
	PersonalChannel string `json:"personal_channel" enum:"on,off,not_granted"`
}

const (
	ImageStorageMetadata = "metadata"
	ImageStorageStored   = "stored"
)

type ImageStorage struct {
	Wanted     string `json:"wanted" enum:"metadata,stored"`
	Actual     string `json:"actual" enum:"metadata,stored"`
	Downgraded bool   `json:"downgraded"`
}

func (t Trace) KeptImages() map[string]bool {
	kept := map[string]bool{}
	if t.ImageStore == nil || t.ImageStore.Actual != ImageStorageStored {
		return kept
	}
	Walk(t, func(_ FrameBlueprint, s Step) {
		if s.Record != nil {
			for _, id := range s.Record.Images {
				kept[id] = true
			}
		}
		if s.Decision == nil || s.Decision.Images == nil {
			return
		}
		for _, im := range s.Decision.Images.Sent {
			kept[im.Image] = true
		}
	})
	return kept
}

type ProfileUse struct {
	Kind      string    `json:"kind" enum:"sender,reference,public_page,personal_channel,sticker_set,custom_emoji"`
	Target    string    `json:"target"`
	Source    string    `json:"source" enum:",fetched,cache,task,sample"`
	FetchedAt time.Time `json:"fetched_at"`
	Status    string    `json:"status" enum:"ok,not_found,failed,over_budget,unsupported"`
}

type ImageEntry struct {
	ID           string  `json:"id"`
	Kind         string  `json:"kind" enum:"photo,sticker,gif_first,gif_last,thumbnail,sender_avatar,channel_avatar,channel_post"`
	Owner        string  `json:"owner" enum:"message,sender"`
	Media        *int    `json:"media,omitempty"`
	FileID       string  `json:"file_id"`
	FileUniqueID string  `json:"file_unique_id"`
	Width        *int    `json:"width"`
	Height       *int    `json:"height"`
	Bytes        *int64  `json:"bytes"`
	Key          *string `json:"key" doc:"Image key; null when the image was not fetched"`
	Status       string  `json:"status" enum:"ok,too_large,unavailable,decode_failed,over_budget,failed"`
	Stored       bool    `json:"stored" doc:"This group can view the image"`
}

const (
	ImageOwnerMessage = "message"
	ImageOwnerSender  = "sender"
)

type DecisionImages struct {
	Sent   []SentImage `json:"sent"`
	Reason string      `json:"reason" enum:",llm_upstream_disallows_images"`
}

type SentImage struct {
	Ref   string `json:"ref"`
	Image string `json:"image"`
}

type Step struct {
	NodeID     string               `json:"node_id"`
	Kind       string               `json:"kind"`
	Name       string               `json:"name"`
	StartedAt  time.Time            `json:"started_at"`
	DurationMS int64                `json:"duration_ms"`
	Status     string               `json:"status"`
	Port       *string              `json:"port"`
	Error      *StepError           `json:"error,omitempty"`
	Decision   *DecisionStep        `json:"decision,omitempty"`
	Condition  *ConditionStep       `json:"condition,omitempty"`
	Action     *ActionStep          `json:"action,omitempty"`
	Labels     *StepLabels          `json:"labels,omitempty"`
	KV         *KVStep              `json:"kv,omitempty"`
	Record     *StepRecord          `json:"record,omitempty"`
	Stop       string               `json:"stop,omitempty" enum:"would_stop"`
	Inputs     map[string]StepInput `json:"inputs,omitempty"`
	Call       *Call                `json:"call,omitempty"`
	// Quick condition: "yes" or "no", and the ticked boxes that did not hold.
	Result string   `json:"result,omitempty" enum:",yes,no"`
	Unmet  []string `json:"unmet,omitempty"`
	// Switch: the branch taken ("else" when none held) and each expression evaluated up to it.
	Branch string       `json:"branch,omitempty"`
	Evals  []SwitchEval `json:"evals,omitempty"`
}

type SwitchEval struct {
	Branch string     `json:"branch"`
	Value  *bool      `json:"value"`
	Reads  []Read     `json:"reads"`
	Error  *ExprIssue `json:"error,omitempty"`
}

type KVStep struct {
	Op       string            `json:"op"`
	Args     map[string]string `json:"args"`
	Write    bool              `json:"write"`
	DryRun   bool              `json:"dry_run,omitempty"`
	WaitedMS int64             `json:"waited_ms"`
	Result   *KVResult         `json:"result,omitempty"`
	Error    *ExprIssue        `json:"error,omitempty"`
}

type KVResult struct {
	Exists *bool `json:"exists,omitempty"`
	Value  any   `json:"value,omitempty"`
	Number any   `json:"number,omitempty"`
	Bool   any   `json:"bool,omitempty"`
	OK     *bool `json:"ok,omitempty"`
	Full   bool  `json:"full"`
}

// StepRecord is a record node's step. The first four are only set in a dry run; subject_missing is set in
// any run, and only when true. images lists the trace images the node fetched from the subject message
// because it stores images.
type StepRecord struct {
	WouldRecord    bool     `json:"would_record,omitempty"`
	Labels         []string `json:"labels,omitempty"`
	ImageStorage   string   `json:"image_storage,omitempty" enum:"metadata,stored"`
	Downgraded     bool     `json:"downgraded,omitempty"`
	SubjectMissing bool     `json:"subject_missing,omitempty"`
	Images         []string `json:"images,omitempty"`
}

type StepLabels struct {
	Added   []string `json:"added"`
	Dropped []string `json:"dropped"`
}

type ActionStep struct {
	Action      string            `json:"action" enum:"delete_message,kick,ban,mute,send_message,dm_admins,approve_join_request,decline_join_request,delete_service_message,delete_sent_message"`
	Result      string            `json:"result" enum:",ok,failed,undelivered,rate_limited,dry_run"`
	Reason      string            `json:"reason"`
	Raw         string            `json:"raw"`
	Effective   string            `json:"effective"`
	Target      *ActionTarget     `json:"target"`
	MessageID   *int              `json:"message_id"`
	Seconds     *int              `json:"seconds"`
	Text        string            `json:"text"`
	Truncated   bool              `json:"truncated"`
	Reads       []Read            `json:"reads"`
	Error       *ExprIssue        `json:"error"`
	Mentions    []ActionMention   `json:"mentions"`
	ReplyTo     *int              `json:"reply_to"`
	DeleteAfter *int              `json:"delete_after"`
	Recipients  []ActionRecipient `json:"recipients"`
	Attempts    []Attempt         `json:"attempts,omitempty"`
}

type ActionTarget struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Channel bool   `json:"channel"`
}

type ActionMention struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Username string `json:"username,omitempty"`
	Channel  bool   `json:"channel,omitempty"`
	Source   string `json:"source,omitempty" required:"false" enum:"event,admins,fixed"`
}

type ActionRecipient struct {
	ID       int64     `json:"id"`
	Name     string    `json:"name"`
	Result   string    `json:"result" enum:"ok,failed,undelivered,rate_limited,dry_run"`
	Reason   string    `json:"reason"`
	Merged   int       `json:"merged"`
	Text     string    `json:"text,omitempty"`
	Attempts []Attempt `json:"attempts,omitempty"`
}

type ConditionStep struct {
	Expr   string     `json:"expr"`
	Result *bool      `json:"result"`
	Reads  []Read     `json:"reads"`
	Error  *ExprIssue `json:"error,omitempty"`
}

type Read struct {
	Path  string `json:"path"`
	Nil   bool   `json:"nil"`
	Value any    `json:"value,omitempty"`
	NilAt string `json:"nil_at,omitempty"`
}

type ExprIssue struct {
	Code   string `json:"code"`
	From   int    `json:"from"`
	To     int    `json:"to"`
	Param  string `json:"param"`
	Detail string `json:"detail"`
	Field  string `json:"field,omitempty"`
}

type StepError struct {
	Category string `json:"category" enum:"unavailable,upstream,timeout,internal,nil_input,expression,action,quota,group_kv,service_bot_changed"`
	Reason   string `json:"reason"`
}

type LLMUpstreamRef struct {
	Kind string `json:"kind"`
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type DecisionStep struct {
	LLMUpstream       *LLMUpstreamRef   `json:"llm_upstream"`
	Model             string            `json:"model"`
	KeyType           string            `json:"key_type"`
	Requests          int               `json:"requests"`
	InputTokens       *int64            `json:"input_tokens"`
	OutputTokens      *int64            `json:"output_tokens"`
	Material          json.RawMessage   `json:"material"`
	Response          json.RawMessage   `json:"response"`
	ResponseTruncated bool              `json:"response_truncated"`
	Answers           map[string]Answer `json:"answers"`
	Missing           []Missing         `json:"missing"`
	Images            *DecisionImages   `json:"images"`
	Attempts          []Attempt         `json:"attempts,omitempty"`
	QuotaResetAt      *time.Time        `json:"quota_reset_at,omitempty"`
}

type Attempt struct {
	StartedAt    time.Time `json:"started_at"`
	DurationMS   int64     `json:"duration_ms"`
	WaitedMS     *int64    `json:"waited_ms,omitempty"`
	Outcome      string    `json:"outcome"`
	Requests     *int      `json:"requests,omitempty"`
	RetryAfterMS *int64    `json:"retry_after_ms,omitempty"`
	Stop         string    `json:"stop,omitempty" enum:"retries_exhausted,wait_exceeds_deadline"`
}

type Answer struct {
	Yes           *bool              `json:"yes,omitempty"`
	Choice        string             `json:"choice,omitempty"`
	Uncertain     bool               `json:"uncertain,omitempty"`
	Probability   *float64           `json:"probability,omitempty"`
	Probabilities map[string]float64 `json:"probabilities,omitempty"`
	Confidence    *float64           `json:"confidence,omitempty"`
}

type Missing struct {
	Kind   string `json:"kind"`
	Status string `json:"status"`
}

type Summary struct {
	Excerpt string          `json:"excerpt"`
	Subject *Subject        `json:"subject"`
	Answers []AnswerSummary `json:"answers"`
	Link    *string         `json:"link"`
	Failed  *FailedSummary  `json:"failed"`
}

type FailedSummary struct {
	Blueprint string `json:"blueprint" doc:"Key of the blueprint the failed step is in"`
	Node      string `json:"node"`
	Category  string `json:"category"`
	Reason    string `json:"reason"`
}

type Subject struct {
	Name     string  `json:"name"`
	Username *string `json:"username"`
}

type AnswerSummary struct {
	Node        string   `json:"node"`
	Question    string   `json:"question"`
	Answer      string   `json:"answer"`
	Probability *float64 `json:"probability,omitempty"`
}

func BuildSummary(t Trace, chat material.Chat) Summary {
	s := Summary{Answers: []AnswerSummary{}}
	snap := t.Snapshot.Subject(t.Subject)
	switch {
	case snap.Message != nil:
		m := snap.Message
		switch {
		case m.Text != "":
			s.Excerpt = cutRunes(string(m.Text), ExcerptRunes)
		case m.Caption != "":
			s.Excerpt = cutRunes(string(m.Caption), ExcerptRunes)
		case len(m.Media) > 0:
			s.Excerpt = "[" + m.Media[0].Type + "]"
		}
		if p, c := snap.Sender(); c != nil {
			s.Subject = &Subject{Name: c.Title, Username: c.Username}
		} else if p != nil {
			s.Subject = &Subject{Name: p.Name, Username: p.Username}
		}
		if link := material.MessageLink(chat, m.ID); link != "" {
			s.Link = &link
		}
	case snap.Join != nil:
		s.Excerpt = cutRunes(snap.Join.Member.Name, ExcerptRunes)
		s.Subject = &Subject{Name: snap.Join.Member.Name, Username: snap.Join.Member.Username}
	case snap.JoinRequest != nil:
		a := snap.JoinRequest.Applicant
		s.Excerpt = cutRunes(a.Name, ExcerptRunes)
		s.Subject = &Subject{Name: a.Name, Username: a.Username}
	}
	Walk(t, func(bp FrameBlueprint, st Step) {
		if st.Decision == nil || st.Status != StatusOK {
			return
		}
		names := make([]string, 0, len(st.Decision.Answers))
		for q := range st.Decision.Answers {
			names = append(names, q)
		}
		slices.Sort(names)
		for _, q := range names {
			a := st.Decision.Answers[q]
			s.Answers = append(s.Answers, AnswerSummary{Node: st.Name, Question: q, Answer: llmclient.Answer{Uncertain: a.Uncertain, Yes: a.Yes != nil && *a.Yes, Choice: a.Choice}.Word(), Probability: a.Probability})
		}
	})
	if bp, st, ok := FailedStep(t); ok {
		s.Failed = &FailedSummary{Blueprint: bp.Key, Node: st.Name, Category: st.Error.Category, Reason: st.Error.Reason}
	}
	fit(&s)
	return s
}

// FailedStep is the step that made the execution fail, with the blueprint it is in; the summary and the
// temporary execution log list both name it. A failure inside a call was caught, and is left out, when the
// call step took its failed output and the frame went on after it; a failed output with no edge ends the
// frame there, and that failure is the execution's. When an aborted call's node failed as well, the step
// inside is the one that went wrong, so it wins over the call step.
func FailedStep(t Trace) (FrameBlueprint, *Step, bool) {
	return failedIn(t.Main)
}

func failedIn(f Frame) (FrameBlueprint, *Step, bool) {
	var bp FrameBlueprint
	var out *Step
	for i := range f.Steps {
		st := &f.Steps[i]
		caught := st.Port != nil && *st.Port == PortFailed && i < len(f.Steps)-1
		if st.Call != nil && st.Call.Frame != nil && !caught {
			if ib, is, ok := failedIn(*st.Call.Frame); ok {
				bp, out = ib, is
				continue
			}
		}
		if st.Status == StatusFailed && st.Error != nil {
			bp, out = f.Blueprint, st
		}
	}
	return bp, out, out != nil
}

func fit(s *Summary) {
	size := func() int { b, _ := json.Marshal(s); return len(b) }
	for size() > SummaryMaxBytes && s.Excerpt != "" {
		n := utf8.RuneCountInString(s.Excerpt) / 2
		s.Excerpt = cutRunes(s.Excerpt, n)
	}
	for size() > SummaryMaxBytes && len(s.Answers) > 0 {
		s.Answers = s.Answers[:len(s.Answers)-1]
	}
}

func cutRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	i := 0
	for j := range s {
		if i == n {
			return s[:j]
		}
		i++
	}
	return s
}

type Options struct {
	DB       *gorm.DB
	KV       *kv.Store
	Clock    func() time.Time
	TraceTTL time.Duration
	TraceCap int
	Log      *slog.Logger
}

type Service struct {
	o Options
}

const (
	DefaultTraceTTL = 24 * time.Hour
	DefaultTraceCap = 50
)

func New(o Options) *Service {
	if o.Clock == nil {
		o.Clock = time.Now
	}
	if o.TraceTTL == 0 {
		o.TraceTTL = DefaultTraceTTL
	}
	if o.TraceCap == 0 {
		o.TraceCap = DefaultTraceCap
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	return &Service{o: o}
}

func (s *Service) WriteRecord(ctx context.Context, t Trace) error {
	if t.Commit == nil {
		return errors.New("trace: execution record needs a commit")
	}
	sum, err := json.Marshal(BuildSummary(t, t.Snapshot.Chat))
	if err != nil {
		return fmt.Errorf("summary: %w", err)
	}
	t.KeptFor = ""
	if t.Labels == nil {
		t.Labels = []string{}
	}
	tr, err := json.Marshal(t)
	if err != nil {
		return fmt.Errorf("trace: %w", err)
	}
	r := store.ExecutionRecord{
		CreatedAt: s.o.Clock().UTC(),
		GroupID:   t.GroupID,
		CommitID:  *t.Commit,
		Event:     t.Event,
		Trigger:   t.Trigger,
		Edited:    t.Edited,
		TaskID:    t.Task,
		Summary:   string(sum),
		Trace:     string(tr),
	}
	if r.Trigger == "" {
		r.Trigger = TriggerAuto
	}
	if t.Bot != nil {
		id := t.Bot.ID
		r.BotID, r.BotOwnerTgID = &id, t.Bot.OwnerTgID
	}
	snap := t.Snapshot.Subject(t.Subject)
	switch {
	case snap.Message != nil:
		id := int64(snap.Message.ID)
		r.TgMessageID = &id
		if p, c := snap.Sender(); c != nil {
			r.SubjectTgID = &c.ID
		} else if p != nil {
			r.SubjectTgID = &p.ID
		}
	case snap.Join != nil:
		id := snap.Join.Member.ID
		r.SubjectTgID = &id
	case snap.JoinRequest != nil:
		id := snap.JoinRequest.Applicant.ID
		r.SubjectTgID = &id
	}
	return s.o.DB.Transaction(func(tx *gorm.DB) error {
		if err := store.InsertRecord(ctx, tx, &r); err != nil {
			return err
		}
		if err := store.InsertRecordLabels(ctx, tx, r.ID, r.GroupID, t.Labels); err != nil {
			return err
		}
		if err := store.InsertRecordBlueprints(ctx, tx, r.ID, recordBlueprints(t)); err != nil {
			return err
		}
		refs := imageRefs(t)
		for i := range refs {
			refs[i].RecordID = &r.ID
		}
		return store.InsertImageRefs(ctx, tx, refs)
	})
}

func recordBlueprints(t Trace) []store.ExecutionRecordBlueprint {
	here := map[string]bool{}
	for _, r := range t.Recorded {
		here[r.Blueprint] = true
	}
	var rows []store.ExecutionRecordBlueprint
	seen := map[int64]bool{}
	frames(t.Main, func(f Frame) {
		if f.Blueprint.ID == t.Main.Blueprint.ID || seen[f.Blueprint.ID] {
			return
		}
		seen[f.Blueprint.ID] = true
		rows = append(rows, store.ExecutionRecordBlueprint{BlueprintID: f.Blueprint.ID, RecordedHere: here[f.Blueprint.Key]})
	})
	return rows
}

func imageRefs(t Trace) []store.ImageRef {
	var refs []store.ImageRef
	kept := t.KeptImages()
	at := map[string]int{}
	for _, it := range t.Images {
		if !it.Stored || it.Key == nil {
			continue
		}
		i, ok := at[*it.Key]
		if !ok {
			i = len(refs)
			at[*it.Key] = i
			refs = append(refs, store.ImageRef{GroupID: t.GroupID, Key: *it.Key})
		}
		refs[i].Strong = refs[i].Strong || kept[it.ID]
	}
	return refs
}

func (s *Service) ListRecords(ctx context.Context, groupID int64, f store.RecordFilter, offset, limit int) ([]store.RecordListItem, int64, error) {
	total, err := store.CountRecords(ctx, s.o.DB, groupID, f)
	if err != nil {
		return nil, 0, err
	}
	items, err := store.ListRecords(ctx, s.o.DB, groupID, f, offset, limit)
	if err != nil {
		return nil, 0, err
	}
	ids := make([]int64, len(items))
	for i, it := range items {
		ids[i] = it.ID
	}
	labels, err := store.RecordLabels(ctx, s.o.DB, ids)
	if err != nil {
		return nil, 0, err
	}
	for i := range items {
		items[i].Labels = labels[items[i].ID]
		if items[i].Labels == nil {
			items[i].Labels = []string{}
		}
	}
	return items, total, nil
}

func (s *Service) GetRecord(ctx context.Context, groupID, id int64) (*store.ExecutionRecord, *Trace, error) {
	r, err := store.GetRecord(ctx, s.o.DB, groupID, id)
	if err != nil {
		return nil, nil, err
	}
	t, err := DecodeTrace([]byte(r.Trace))
	if err != nil {
		return nil, nil, fmt.Errorf("record %d trace: %w", id, err)
	}
	return r, &t, nil
}
