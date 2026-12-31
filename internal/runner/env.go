package runner

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/madousho-ai/madoumaki/internal/imaging"

	"github.com/madousho-ai/madoumaki/internal/actions"
	"github.com/madousho-ai/madoumaki/internal/blueprint"
	"github.com/madousho-ai/madoumaki/internal/enrich"
	"github.com/madousho-ai/madoumaki/internal/grants"
	"github.com/madousho-ai/madoumaki/internal/groupkv"

	"github.com/madousho-ai/madoumaki/internal/llmupstreams"
	"github.com/madousho-ai/madoumaki/internal/material"
	"github.com/madousho-ai/madoumaki/internal/nodes"
	"github.com/madousho-ai/madoumaki/internal/profiles"
	"github.com/madousho-ai/madoumaki/internal/records"
	"github.com/madousho-ai/madoumaki/internal/store"
)

// execState is what one execution shares across every frame it enters.
type execState struct {
	r         *Runner
	exec      *execution
	taskID    string
	group     *store.Group
	snap      material.Snapshot
	evt       nodes.Evt
	runAt     int64
	tr        *records.Trace
	botID     int64
	epoch     int64
	ownerTgID int64
	// Set when a node failed because the group's service bot changed: the rest of the execution would act
	// through a bot that no longer serves the group.
	botChanged bool
	deleted    map[int]bool
	session    *enrich.Session
	grants     grants.Set
	overlay    *groupkv.Overlay
	// Main blueprint node ID → the sub blueprint it called when the bypass was set (T078 loads these).
	bypasses map[string]int64
	loadSub  subLoader
	subs     map[string]*subGraph
	// Every sub blueprint frame entered, for the temporary execution logs written per sub blueprint at the end.
	entered  []subFrame
	log      *slog.Logger
	admins   []nodes.Admin
	adminsOK bool
	pngs     map[string]*imaging.Image
	pooled   map[string]bool
	dry      bool
}

func newExecState(r *Runner, taskID string, g *store.Group, tr *records.Trace, log *slog.Logger) *execState {
	return &execState{r: r, log: log, taskID: taskID, group: g, snap: tr.Snapshot, evt: nodes.EvtValue(tr.Event, tr.Snapshot),
		runAt: tr.StartedAt.Unix(), tr: tr, deleted: map[int]bool{}}
}

// frame is one graph being walked: the main blueprint, or one call of a sub blueprint. Blueprint variables and
// material enrichment belong to the frame; everything else is the execution's. It is the nodes.Env a node of
// this graph runs against.
type frame struct {
	*execState
	bp     records.FrameBlueprint
	graph  *blueprint.Graph
	main   bool
	plain  []nodes.PlainInput
	inputs map[string]nodes.Arg
	vars   map[string]nodes.Value
	rec    *records.Frame
	node   *blueprint.GraphNode
	// The call the running node made, if any; walk moves it onto the node's step.
	call *records.Call
}

var _ nodes.Env = (*frame)(nil)

func (s *execState) newFrame(bp records.FrameBlueprint, g *blueprint.Graph, main bool, en nodes.Enrich, rec *records.Frame) *frame {
	rec.Blueprint = bp
	if rec.Steps == nil {
		rec.Steps = []records.Step{}
	}
	f := &frame{execState: s, bp: bp, graph: g, main: main, vars: map[string]nodes.Value{}, rec: rec}
	f.startEnrichment(en)
	return f
}

// frameEnd is how walking a frame ended; the caller of the frame decides what it means for the execution.
type frameEnd int

const (
	frameReturned frameEnd = iota
	frameFailed
	// The execution must not go on in any frame (service bot changed); a call node does not take its failed output.
	frameAborted
	// A stop node, here or in a called sub blueprint: the execution ends normally.
	frameStopped
)

// subGraph is a sub blueprint version as one execution uses it. Calling the same sub blueprint twice makes
// two frames that share only this.
type subGraph struct {
	bp     records.FrameBlueprint
	graph  *blueprint.Graph
	sig    nodes.Signature
	start  *blueprint.GraphNode
	enrich nodes.Enrich
	// debug: the sub blueprint's debug mode was on when the execution first reached it.
	debug bool
}

// subFrame is one call of a sub blueprint, in the order the execution entered them. caught: its failure
// was caught by the call node's failed output.
type subFrame struct {
	sg     *subGraph
	frame  *records.Frame
	caught bool
}

// subLoader reads a sub blueprint by key: from the execution's commit, or from the workspace in a dry run.
type subLoader func(ctx context.Context, key string) (*subGraph, error)

var (
	errCallDepth     = errors.New("runner: a sub blueprint cannot call another one")
	errSubUnreadable = errors.New("runner: sub blueprint has no usable start node")
)

// abortError carries a sub blueprint's abort up through its call node, so the main frame aborts too
// instead of the call node taking its failed output.
type abortError struct{ cause records.StepError }

func (e *abortError) Error() string {
	return "runner: execution aborted in a sub blueprint: " + e.cause.Reason
}

func newSubGraph(bp records.FrameBlueprint, g *blueprint.Graph) (*subGraph, error) {
	sg := &subGraph{bp: bp, graph: g, sig: blueprint.Signature(*g)}
	k, _ := nodes.Get(nodes.KindStart)
	for i := range g.Nodes {
		if g.Nodes[i].Kind != nodes.KindStart {
			continue
		}
		c, errs := k.ParseConfig(g.Nodes[i].Config)
		sc, ok := c.(*nodes.StartConfig)
		if len(errs) > 0 || !ok || sg.start != nil {
			return nil, errSubUnreadable
		}
		sg.start, sg.enrich = &g.Nodes[i], sc.Enrich
	}
	if sg.start == nil {
		return nil, errSubUnreadable
	}
	return sg, nil
}

func (s *execState) sub(ctx context.Context, key string) (*subGraph, error) {
	if sg, ok := s.subs[key]; ok {
		return sg, nil
	}
	if s.loadSub == nil {
		return nil, fmt.Errorf("runner: no sub blueprint %q", key)
	}
	sg, err := s.loadSub(ctx, key)
	if err != nil {
		return nil, err
	}
	if s.subs == nil {
		s.subs = map[string]*subGraph{}
	}
	s.subs[key] = sg
	return sg, nil
}

var _ nodes.Caller = (*frame)(nil)

// Call runs a sub blueprint for the call node f is running, in a new frame, and leaves the call for the step
// (walk attaches f.call to the node's step). How the frame ended maps to research R8: walked off the end →
// returned; stop node → stopped (the node ends the execution); a node failed → failed (the node takes its
// failed output); aborted → an error, so no failed output is taken.
func (f *frame) Call(ctx context.Context, req nodes.CallRequest) (nodes.CallResult, error) {
	if !f.main {
		return nodes.CallResult{}, errCallDepth
	}
	sg, err := f.sub(ctx, req.Blueprint)
	if err != nil {
		return nodes.CallResult{}, err
	}
	in := make(map[string]nodes.Arg, len(req.Inputs))
	for name, a := range req.Inputs {
		in[name] = withoutLookups(a)
	}
	rec := &records.Frame{Inputs: frameInputs(in)}
	child := f.newFrame(sg.bp, sg.graph, false, sg.enrich, rec)
	child.plain, child.inputs = sg.sig.Inputs, in
	f.call = &records.Call{Frame: rec}
	f.entered = append(f.entered, subFrame{sg: sg, frame: rec})
	entered := len(f.entered) - 1
	end := f.r.walk(ctx, child, sg.start, f.log)
	var res nodes.CallResult
	switch end {
	case frameStopped:
		res.End = nodes.CallStopped
	case frameFailed:
		res.End = nodes.CallFailed
		f.entered[entered].caught = f.wired(f.node.ID, nodes.PortFailed)
	case frameAborted:
		f.call.End = records.CallAborted
		return nodes.CallResult{}, &abortError{cause: lastError(rec)}
	default:
		res.End = nodes.CallReturned
	}
	f.call.End = res.End
	return res, nil
}

func (f *frame) wired(node, port string) bool {
	return slices.ContainsFunc(f.graph.Edges, func(e blueprint.Edge) bool { return e.From == node && e.Port == port })
}

// withoutLookups drops what an earlier frame looked up about a participant (research R25): the callee
// decides with its own enrichment settings whether it may see a personal channel or admin status.
func withoutLookups(a nodes.Arg) nodes.Arg {
	if p, ok := a.Value.(nodes.ParticipantValue); ok {
		p.PersonalChannel, p.ChannelLooked = nil, false
		p.IsAdmin, p.AdminLooked = false, false
		a.Value = p
	}
	return a
}

// bypassed reports whether the call node n of the main blueprint is bypassed. A row set while the node
// called another sub blueprint does not count.
func (f *frame) bypassed(ctx context.Context, n *blueprint.GraphNode, cc *nodes.CallConfig) bool {
	callee, ok := f.bypasses[n.ID]
	if !f.main || !ok {
		return false
	}
	sg, err := f.sub(ctx, cc.Blueprint)
	return err == nil && sg.bp.ID == callee
}

// nilSource names the snapshot property a reference that read nil points at, for the step's inputs.
func (f *frame) nilSource(ref string) string {
	if ref == nodes.RootEvt {
		return f.evt.Root().Snapshot
	}
	if name, ok := strings.CutPrefix(ref, nodes.RootInput+"."); ok {
		return f.inputs[name].Snapshot
	}
	if name, ok := strings.CutPrefix(ref, nodes.RootEvt+"."); ok {
		return f.evt.Props[name].Snapshot
	}
	return ""
}

func lastError(f *records.Frame) records.StepError {
	for i := len(f.Steps) - 1; i >= 0; i-- {
		if e := f.Steps[i].Error; e != nil {
			return *e
		}
	}
	return internalErr()
}

// frameInputs records what each plain input got; a message or participant is named by its snapshot
// property, never copied.
func frameInputs(in map[string]nodes.Arg) map[string]records.InputGot {
	out := make(map[string]records.InputGot, len(in))
	for name, a := range in {
		g := records.InputGot{Snapshot: a.Snapshot, Nil: a.Value == nil}
		switch a.Value.(type) {
		case string, float64, bool:
			if a.Snapshot == "" {
				g.Value = a.Value
			}
		}
		out[name] = g
	}
	return out
}

func (f *frame) startEnrichment(src nodes.Enrich) {
	state := func(on, granted bool) string {
		switch {
		case !on:
			return records.EnrichmentOff
		case !granted:
			return records.EnrichmentNotGranted
		}
		return records.EnrichmentOn
	}
	g := f.grants
	f.rec.Enrich = &records.Enrichment{
		References:      state(src.References, g.References),
		PublicPages:     state(src.PublicPages, g.PublicPages),
		Images:          state(src.Images, g.Images),
		PersonalChannel: state(src.PersonalChannel, g.PersonalChannel),
	}
}

// startImageStorage is what an execution keeps with no record node walked; each record node walked replaces it
// with its own setting (recordImageStorage), so the last one walked decides.
func (s *execState) startImageStorage() {
	s.tr.ImageStore = &records.ImageStorage{Wanted: records.ImageStorageMetadata, Actual: records.ImageStorageMetadata}
}

func (s *execState) recordImageStorage(n *blueprint.GraphNode) {
	is := &records.ImageStorage{Wanted: records.ImageStorageMetadata, Actual: records.ImageStorageMetadata}
	k, _ := nodes.Get(nodes.KindRecordSink)
	c, errs := k.ParseConfig(n.Config)
	if rc, ok := c.(*nodes.RecordSinkConfig); ok && len(errs) == 0 && rc.ImageStorage == nodes.ImageStorageStored {
		is.Wanted = records.ImageStorageStored
		if s.grants.ImageStorage {
			is.Actual = records.ImageStorageStored
		} else {
			is.Downgraded = true
		}
	}
	s.tr.ImageStore = is
}

func (f *frame) on(it grants.Item) bool {
	en := f.rec.Enrich
	if en == nil {
		return false
	}
	switch it {
	case grants.References:
		return en.References == records.EnrichmentOn
	case grants.PublicPages:
		return en.PublicPages == records.EnrichmentOn
	case grants.Images:
		return en.Images == records.EnrichmentOn
	case grants.PersonalChannel:
		return en.PersonalChannel == records.EnrichmentOn
	case grants.ImageStorage:
		return false
	}
	return false
}

func (f *frame) Frame() nodes.Frame {
	return nodes.Frame{Evt: f.evt, InSub: !f.main, Plain: f.plain, Inputs: f.inputs, Vars: f.vars}
}

// parseContext binds a node of this frame. A call node needs its callee's signature, read from the callee's
// version only when the node is reached.
func (f *frame) parseContext(ctx context.Context, cfg nodes.Config) nodes.ParseContext {
	pc := nodes.ParseContext{Event: f.evt.Event, Inputs: f.plain, InSub: !f.main}
	if cc, ok := cfg.(*nodes.CallConfig); ok && cc != nil {
		if sg, err := f.sub(ctx, cc.Blueprint); err == nil {
			pc.Callees = map[string]nodes.Signature{cc.Blueprint: sg.sig}
		} else {
			f.log.ErrorContext(ctx, "runner read sub blueprint failed", "blueprint", cc.Blueprint, "err", err)
		}
	}
	return pc
}

func (e *frame) Snapshot() material.Snapshot { return e.snap }
func (e *frame) TaskID() string              { return e.taskID }
func (e *frame) GroupID() int64              { return e.group.ID }

func (e *frame) Group() nodes.GroupInfo {
	return nodes.GroupInfo{ID: e.group.ID, ChatID: e.group.ChatID, Type: e.group.Type, Title: e.group.Title}
}

func (e *frame) Deleted(messageID int) bool { return e.deleted[messageID] }

func (e *frame) KV(ctx context.Context, req nodes.KVRequest) (nodes.KVOutcome, error) {
	svc := e.r.o.GroupKV
	if svc == nil {
		return nodes.KVOutcome{}, errors.New("runner: no group kv service")
	}
	if e.dry {
		return e.kvDry(ctx, svc, req)
	}
	eff, err := svc.Cached(ctx, e.group.ID)
	if err != nil {
		return nodes.KVOutcome{}, &groupkv.Error{Reason: groupkv.ReasonStorage}
	}
	if eff.Disabled {
		return nodes.KVOutcome{}, &groupkv.Error{Reason: groupkv.ReasonDisabled}
	}
	var waited time.Duration
	if eff.Rate != groupkv.Unlimited {
		leave, ok := e.r.admit(e.group.ID)
		if !ok {
			return nodes.KVOutcome{}, &groupkv.Error{Reason: groupkv.ReasonBusy}
		}
		defer leave()
		t, err := svc.Take(ctx, e.group.ID, req.MaxWait)
		if err != nil {
			return nodes.KVOutcome{}, err
		}
		if !t.Free && t.Wait > 0 {
			start := e.r.now()
			err := e.r.park(ctx, e.exec, func(ctx context.Context) error {
				defer leave()
				return svc.Await(ctx, t)
			})
			waited = e.r.now().Sub(start)
			if err != nil {
				return nodes.KVOutcome{Waited: waited}, err
			}
		}
		leave()
	}
	res, err := svc.Exec(ctx, groupkv.Request{GroupID: e.group.ID, Cmd: req.Cmd, Args: req.Args})
	if err != nil {
		return nodes.KVOutcome{Waited: waited}, err
	}
	return nodes.KVOutcome{Result: res, Waited: waited}, nil
}

func (e *frame) kvDry(ctx context.Context, svc *groupkv.Service, req nodes.KVRequest) (nodes.KVOutcome, error) {
	eff, err := svc.Effective(ctx, e.group.ID)
	if err != nil {
		return nodes.KVOutcome{}, &groupkv.Error{Reason: groupkv.ReasonStorage}
	}
	if eff.Disabled {
		return nodes.KVOutcome{}, &groupkv.Error{Reason: groupkv.ReasonDisabled}
	}
	if e.overlay == nil {
		e.overlay = groupkv.NewOverlay()
	}
	res, err := svc.ExecOverlay(ctx, e.overlay, groupkv.Request{GroupID: e.group.ID, Cmd: req.Cmd, Args: req.Args})
	if err != nil {
		return nodes.KVOutcome{}, err
	}
	return nodes.KVOutcome{Result: res, DryRun: req.Cmd.Write}, nil
}

func (e *frame) RunAt() int64 { return e.runAt }

func (e *frame) RecordURL() string {
	if len(e.tr.Recorded) == 0 {
		return ""
	}
	return fmt.Sprintf("%s/groups/%d/records/by-trace/%s", strings.TrimRight(e.r.o.PublicURL, "/"), e.group.ID, e.tr.Task)
}

func (e *frame) Act(ctx context.Context, req actions.Request) actions.Result {
	g := e.group
	req.Group = actions.GroupInfo{ID: g.ID, ChatID: g.ChatID, Type: g.Type, Title: g.Title, MuteChannelAsBan: g.MuteChannelAsBan}
	req.BotID, req.Epoch, req.OwnerTgID = e.botID, e.epoch, e.ownerTgID
	req.Source = actions.Source{Kind: store.ActionSourceBlueprint, BlueprintID: e.bp.ID, BlueprintName: e.bp.Name,
		Version: e.bp.Version, TaskID: e.taskID}
	if e.node != nil {
		req.Source.NodeID, req.Source.NodeName = e.node.ID, e.node.Name
	}
	if e.dry {
		if e.r.o.Plan == nil {
			return actions.Result{Result: actions.ResultFailed, Reason: ReasonInternal}
		}
		res := e.r.o.Plan.Plan(ctx, req)
		if req.Action == actions.ActionDeleteMessage && res.Result != actions.ResultFailed {
			e.deleted[req.MessageID] = true
		}
		return res
	}
	if e.r.o.Actions == nil {
		return actions.Result{Result: actions.ResultFailed, Reason: ReasonInternal}
	}
	res := e.r.o.Actions.Do(ctx, req)
	if req.Action == actions.ActionDeleteMessage && res.Result == actions.ResultOK {
		e.deleted[req.MessageID] = true
	}
	return res
}

func (e *frame) Admins(ctx context.Context) ([]nodes.Admin, error) {
	if e.adminsOK {
		return e.admins, nil
	}
	rows, err := store.ListGroupAdminsWithLanguage(ctx, e.r.o.DB, e.group.ID)
	if err != nil {
		return nil, err
	}
	out := make([]nodes.Admin, 0, len(rows))
	for _, a := range rows {
		ad := nodes.Admin{TgID: a.TelegramID, Name: a.DisplayName, Type: a.AdminType}
		if a.Username != nil {
			ad.Username = *a.Username
		}
		if a.LanguageCode != nil {
			ad.Language = *a.LanguageCode
		}
		out = append(out, ad)
	}
	e.admins, e.adminsOK = out, true
	return out, nil
}

func (e *frame) Invoke(ctx context.Context, req llmupstreams.InvokeRequest) (llmupstreams.InvokeResult, error) {
	switch {
	case e.dry:
		req.Source = llmupstreams.SourceDryRun
	case req.Source == "":
		req.Source = llmupstreams.SourceBlueprint
	}
	return e.r.o.LLMUpstreams.Invoke(ctx, req)
}

func (e *frame) Profile(ctx context.Context, target int64) nodes.ProfileLookup {
	if e.session == nil {
		return nodes.ProfileLookup{Status: profiles.StatusFailed}
	}
	res := e.session.Sender(ctx, target)
	out := nodes.ProfileLookup{Status: res.Status, FromCache: res.Source != enrich.SourceFetched, FetchedAt: res.FetchedAt}
	if res.Status == profiles.StatusOK {
		out.Data = &material.Profile{Bio: res.Bio, Description: res.Description, EmojiStatus: res.EmojiStatus}
	}
	t := strconv.FormatInt(target, 10)
	if res.Source != "" && !slices.ContainsFunc(e.tr.Profiles, func(u records.ProfileUse) bool { return u.Target == t }) {
		e.tr.Profiles = append(e.tr.Profiles, records.ProfileUse{
			Kind: string(profiles.KindSender), Target: t, Source: res.Source, FetchedAt: res.FetchedAt.UTC(), Status: out.Status,
		})
	}
	return out
}

func (e *frame) PersonalChannel(ctx context.Context, p nodes.ParticipantValue) *nodes.PersonalChannel {
	r := e.channel(ctx, p.ID, p.IsChannel)
	if r == nil {
		return nil
	}
	out := &nodes.PersonalChannel{ID: r.ID, Title: r.Title, Username: r.Username}
	if r.Subscribers != nil {
		out.Subscribers = int64(*r.Subscribers)
	}
	if r.Description != nil {
		out.Description = *r.Description
	}
	return out
}

func (e *frame) channel(ctx context.Context, user int64, isChannel bool) *enrich.ChannelResult {
	s := e.session
	if !e.on(grants.PersonalChannel) || isChannel || user == 0 || s == nil {
		return nil
	}
	n := len(s.Uses())
	defer func() {
		for _, u := range s.Uses()[n:] {
			e.recordUse(records.ProfileUse{Kind: u.Kind, Target: u.Target, Source: u.Source, FetchedAt: u.FetchedAt.UTC(), Status: u.Status})
		}
	}()
	sr := s.Sender(ctx, user)
	if sr.Status != profiles.StatusOK || sr.PersonalChat == nil || sr.PersonalChat.ID == 0 {
		return nil
	}
	r := s.PersonalChannel(ctx, user, sr.PersonalChat.ID)
	if r.Status != profiles.StatusOK {
		return nil
	}
	return &r
}

func (e *frame) enrichChannels(ctx context.Context, snap material.Snapshot, blocks []string, extra *material.Extra) map[string]*enrich.ChannelResult {
	got := map[string]*enrich.ChannelResult{}
	for _, b := range []string{material.BlockSender, material.BlockMember} {
		if !slices.Contains(blocks, b) {
			continue
		}
		var user int64
		isChannel := false
		switch {
		case b == material.BlockSender && snap.Message != nil:
			if snap.Message.SenderChat != nil {
				isChannel = true
			} else if snap.Message.From != nil {
				user = snap.Message.From.ID
			}
		case b == material.BlockMember && snap.Join != nil:
			user = snap.Join.Member.ID
		case b == material.BlockMember && snap.JoinRequest != nil:
			user = snap.JoinRequest.Applicant.ID
		default:
			continue
		}
		if extra.Channel == nil {
			extra.Channel = map[string]*material.ChannelMaterial{}
		}
		r := e.channel(ctx, user, isChannel)
		extra.Channel[b] = nil
		if r == nil {
			continue
		}
		got[b] = r
		m := &material.ChannelMaterial{Title: r.Title, Username: r.Username}
		if r.Subscribers != nil {
			m.Subscribers = *r.Subscribers
		}
		if r.Description != nil {
			m.Description = *r.Description
		}
		if p := r.Post; p != nil {
			m.LatestPost = &material.ChannelPost{Date: time.Unix(int64(p.Date), 0).UTC(), Text: p.Text}
		}
		extra.Channel[b] = m
	}
	return got
}

func (e *frame) Enrich(ctx context.Context, snap material.Snapshot, blocks []string, ref llmupstreams.LLMUpstreamRef) nodes.Enriched {
	var out nodes.Enriched
	out.Extra.SenderProfile, out.Missing = nodes.SenderProfile(ctx, e, snap, blocks)
	var channels map[string]*enrich.ChannelResult
	if e.on(grants.PersonalChannel) {
		channels = e.enrichChannels(ctx, snap, blocks, &out.Extra)
	}
	if e.on(grants.References) {
		e.enrichReferences(ctx, snap, blocks, &out.Extra)
	}
	if e.on(grants.Images) && snap.Event == material.EventMessage && snap.Message != nil {
		e.enrichImages(ctx, snap, blocks, ref, channels[material.BlockSender], &out)
	}
	return out
}

func (e *frame) enrichReferences(ctx context.Context, snap material.Snapshot, blocks []string, extra *material.Extra) {
	bios := map[string][]material.Target{}
	for _, b := range []string{material.BlockSender, material.BlockMember} {
		if !slices.Contains(blocks, b) {
			continue
		}
		if bt := material.BioReferences(participantBio(snap, b, extra.SenderProfile)); len(bt) > 0 {
			bios[b] = bt
		}
	}
	refs := map[string]*material.RefProfile{}
	extra.References = refs
	if len(bios) > 0 {
		extra.BioLinks = map[string][]material.BioLink{}
	}
	s := e.session
	if s == nil {
		return
	}
	n := len(s.Uses())
	res := map[string]enrich.RefResult{}
	resolve := func(ts []material.Target) {
		ts = slices.DeleteFunc(ts, func(t material.Target) bool { _, ok := res[t.Key]; return ok })
		if len(ts) == 0 {
			return
		}
		maps.Copy(res, s.References(ctx, ts, e.on(grants.PublicPages)))
	}
	// Message links are resolved before pack lookups and the other fields so that, with the
	// shared lookup budget, what the message itself links to is never starved by side fields.
	resolve(material.MessageTargets(snap, blocks))
	setNames, emojiIDs := material.PackSources(snap, blocks, extra.SenderProfile)
	if len(emojiIDs) > 0 {
		extra.CustomEmoji = s.CustomEmojiSets(ctx, emojiIDs)
		for _, id := range emojiIDs {
			if name := extra.CustomEmoji[id]; name != "" && !slices.Contains(setNames, name) {
				setNames = append(setNames, name)
			}
		}
	}
	if len(setNames) > 0 {
		extra.StickerSets = s.StickerSetTitles(ctx, setNames)
	}
	rest := material.FieldTargets(snap, blocks, *extra)
	for _, b := range []string{material.BlockSender, material.BlockMember} {
		rest = append(rest, bios[b]...)
	}
	resolve(rest)
	for _, u := range s.Uses()[n:] {
		e.recordUse(records.ProfileUse{Kind: u.Kind, Target: u.Target, Source: u.Source, FetchedAt: u.FetchedAt.UTC(), Status: u.Status})
	}
	for k, r := range res {
		refs[k] = r.Profile
	}
	for b, ts := range bios {
		for _, t := range ts {
			extra.BioLinks[b] = append(extra.BioLinks[b], material.BioLink{Text: t.Text, Profile: res[t.Key].Profile})
		}
	}
}

func participantBio(snap material.Snapshot, block string, p *material.Profile) string {
	if block == material.BlockMember && snap.JoinRequest != nil {
		return snap.JoinRequest.Bio
	}
	if block == material.BlockMember && snap.Join == nil || block == material.BlockSender && snap.Message == nil {
		return ""
	}
	if p == nil {
		return ""
	}
	if p.Bio != nil {
		return *p.Bio
	}
	if p.Description != nil {
		return *p.Description
	}
	return ""
}

func (s *execState) recordUse(u records.ProfileUse) {
	if slices.ContainsFunc(s.tr.Profiles, func(x records.ProfileUse) bool { return x.Kind == u.Kind && x.Target == u.Target }) {
		return
	}
	s.tr.Profiles = append(s.tr.Profiles, u)
}
