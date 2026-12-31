package blueprint

import (
	"context"
	"encoding/json"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/madousho-ai/madoumaki/internal/condexpr"
	"github.com/madousho-ai/madoumaki/internal/grants"
	"github.com/madousho-ai/madoumaki/internal/llmupstreams"
	"github.com/madousho-ai/madoumaki/internal/nodes"
)

const MaxGraphErrors = 100

const (
	CodeSchemaUnsupported    = "schema"
	CodeTooManyNodes         = "too_many_nodes"
	CodeIDInvalid            = "id_invalid"
	CodeIDDuplicate          = "dup_id"
	CodeNameInvalid          = "name_invalid"
	CodeNameDuplicate        = "name_duplicate"
	CodePositionInvalid      = "position_invalid"
	CodeRefInvalid           = "ref_invalid"
	CodeRefReserved          = "ref_reserved"
	CodeRefDuplicate         = "dup_ref"
	CodeEntryMissing         = "entry_missing"
	CodeEntryDuplicate       = "entry_dup"
	CodeKindPlacement        = "kind_placement"
	CodeEdgeDangling         = "edge_dangling"
	CodeEdgeEndpointInvalid  = "edge_endpoint_invalid"
	CodePortDuplicate        = "port_dup"
	CodeCycle                = "cycle"
	CodeBlueprintNameDup     = "dup_name"
	CodeFolderMissing        = "folder_missing"
	CodeUnreachable          = "unreachable"
	CodeEventMixed           = "event_mixed"
	CodeCalleeMissing        = "callee_missing"
	CodeCalleeEvent          = "callee_event"
	CodeCalleeBroken         = "callee_broken"
	CodeUncalled             = "uncalled"
	CodeLimit                = "limit"
	CodeReserved             = "reserved"
	CodeLabelsUnrecorded     = "labels_unrecorded"
	CodeLLMUpstreamNotFound  = "llm_upstream_not_found"
	CodePresetNotFound       = "preset_not_found"
	CodeMessageEmpty         = "message_empty"
	CodeGrantOff             = "grant_off"
	CodePublicPagesInactive  = "public_pages_inactive"
	CodeImageStorageInactive = "image_storage_inactive"
	CodeGroupKVDisabled      = "group_kv_disabled"
	CodeKVKeyFreeText        = "kv_key_free_text"
	CodeMaybeNil             = "maybe_nil"
	CodeDecisionUnfiltered   = "decision_unfiltered"
	maxPosition              = 1e6
	reservedOption           = "uncertain"
)

type Warning struct {
	Location string
	Code     string
	From     *int   `json:"from,omitempty"`
	To       *int   `json:"to,omitempty"`
	Param    string `json:"param,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

var graphIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

// ValidateOptions' zero value checks structure only: no LLM upstream lookups,
// no grant warnings.
type ValidateOptions struct {
	GroupID    int64
	Checker    nodes.Checker
	Grants     *grants.Set
	KVDisabled bool
	// SubLimit is the sub blueprint limit; 0 skips step ⑨'s count. Only sub
	// blueprints not in BaseKeys (the base commit's keys) count as new, so a
	// lowered limit does not block editing the ones that already exist.
	SubLimit int
	BaseKeys []string
}

type BlueprintResult struct {
	Errors   []FieldError
	Warnings []Warning
	// NodeEvents is the event each node reached from an entry runs under.
	NodeEvents map[string]string
	// Vars is the expression scope apart from evt: run, input in a sub
	// blueprint, and the blueprint variables of the graph.
	Vars condexpr.Scope
}

type Result struct {
	Blueprints map[string]BlueprintResult
	// Err is a failed LLM upstream lookup; the issues are incomplete when set.
	Err error
}

func (r Result) HasErrors() bool {
	for _, b := range r.Blueprints {
		if len(b.Errors) > 0 {
			return true
		}
	}
	return false
}

// ValidateSet checks the blueprints of s that were changed (no VersionID) plus
// the main blueprint; unchanged sub blueprints only take part in the name check.
func ValidateSet(ctx context.Context, s Set, opts ValidateOptions) Result {
	res := Result{Blueprints: map[string]BlueprintResult{}}
	// Every sub blueprint, changed or not, only lends its signature to the
	// main blueprint's check; one whose signature cannot be read is broken and
	// is kept out of Callees, so only the nodes calling it hear about it.
	callees, broken := map[string]nodes.Signature{}, map[string]bool{}
	for k, b := range s.Blueprints {
		if k == MainKey {
			continue
		}
		if sig, ok := signatureOf(b.Graph); ok {
			callees[k] = sig
		} else {
			broken[k] = true
		}
	}
	recorded := pathRecords(s)
	for _, k := range s.Keys() {
		b := s.Blueprints[k]
		// A VersionID only says the graph is unchanged, so only the graph check is skipped: the name and
		// folder are not part of the version and a commit reuses the version when only they changed.
		if k != MainKey && b.VersionID != nil {
			c := &graphCheck{opts: opts}
			metaIssues(c, s, b)
			if len(c.errs) > 0 {
				res.Blueprints[k] = c.result()
			}
			continue
		}
		c := &graphCheck{main: k == MainKey, g: b.Graph, opts: opts, recorded: recorded}
		if c.main {
			c.callees, c.broken = callees, broken
		}
		if err := c.run(ctx); err != nil && res.Err == nil {
			res.Err = err
		}
		metaIssues(c, s, b)
		res.Blueprints[k] = c.result()
	}
	names := map[string]bool{}
	order := append([]string{MainKey}, slices.DeleteFunc(s.Keys(), func(k string) bool { return k == MainKey })...)
	for _, k := range order {
		b, ok := s.Blueprints[k]
		if !ok {
			continue
		}
		if names[b.Name] {
			r, ok := res.Blueprints[k]
			if !ok {
				r = (&graphCheck{}).result()
			}
			r.Errors = append(r.Errors, FieldError{Field: "name", Code: CodeBlueprintNameDup})
			res.Blueprints[k] = r
			continue
		}
		names[b.Name] = true
	}
	subLimit(s, opts, res)
	uncalled(s, res)
	folderIssues(s, res)
	return res
}

// folderIssues checks the folder table, which belongs to no blueprint; its
// issues go with the main blueprint's, which every check includes. A name is
// held to the blueprint name rules and, like blueprint names, the first key in
// order keeps a duplicated name.
func folderIssues(s Set, res Result) {
	var fes []FieldError
	if len(s.Folders) > MaxFolders {
		fes = append(fes, FieldError{Field: "folders", Code: nodes.CodeTooMany})
	}
	names := map[string]bool{}
	for _, k := range slices.Sorted(maps.Keys(s.Folders)) {
		loc := "folders/" + k
		if !blueprintKeyRe.MatchString(k) {
			fes = append(fes, FieldError{Field: loc, Code: nodes.CodeInvalidChars})
			continue
		}
		name := s.Folders[k]
		switch code := ValidFolderName(name); {
		case code != "":
			fes = append(fes, FieldError{Field: loc + "/name", Code: code})
		case names[name]:
			fes = append(fes, FieldError{Field: loc + "/name", Code: CodeBlueprintNameDup})
		default:
			names[name] = true
		}
	}
	if len(fes) == 0 {
		return
	}
	r := res.Blueprints[MainKey]
	if r.Errors == nil {
		r = BlueprintResult{Errors: []FieldError{}, Warnings: []Warning{}, NodeEvents: map[string]string{}, Vars: condexpr.Scope{}}
	}
	r.Errors = append(r.Errors, fes...)
	res.Blueprints[MainKey] = r
}

// metaIssues are the blueprint's own rules outside its graph: its name and its folder.
func metaIssues(c *graphCheck, s Set, b SetBlueprint) {
	if code := ValidName(b.Name); code != "" {
		c.add("name", code)
	}
	if c.main && b.Folder != "" {
		c.add("folder", nodes.CodeNotApplicable)
	} else if b.Folder != "" {
		if _, ok := s.Folders[b.Folder]; !ok {
			c.add("folder", CodeFolderMissing)
		}
	}
}

// subLimit is step ⑨'s count: past the limit, every new sub blueprint is
// reported and the existing ones never are.
func subLimit(s Set, opts ValidateOptions, res Result) {
	if opts.SubLimit <= 0 {
		return
	}
	var added []string
	total := 0
	for _, k := range s.Keys() {
		if k == MainKey {
			continue
		}
		total++
		if !slices.Contains(opts.BaseKeys, k) {
			added = append(added, k)
		}
	}
	if total <= opts.SubLimit {
		return
	}
	for _, k := range added {
		if r, ok := res.Blueprints[k]; ok {
			r.Errors = append(r.Errors, FieldError{Field: "graph", Code: CodeLimit})
			res.Blueprints[k] = r
		}
	}
}

// pathRecords reports whether the whole path has a record node: the main blueprint, or any sub blueprint a
// call node of the main blueprint names. Labels added anywhere are kept only if one is walked.
func pathRecords(s Set) bool {
	hasRecord := func(g Graph) bool {
		return slices.ContainsFunc(g.Nodes, func(n GraphNode) bool { return n.Kind == nodes.KindRecordSink })
	}
	if hasRecord(s.Blueprints[MainKey].Graph) {
		return true
	}
	for k := range CalledKeys(s) {
		if b, ok := s.Blueprints[k]; ok && k != MainKey && hasRecord(b.Graph) {
			return true
		}
	}
	return false
}

// CalledKeys are the sub blueprint keys the main blueprint's call nodes name.
func CalledKeys(s Set) map[string]bool {
	called := map[string]bool{}
	for _, n := range s.Blueprints[MainKey].Graph.Nodes {
		if n.Kind != nodes.KindCallBlueprint {
			continue
		}
		var cfg struct {
			Blueprint string `json:"blueprint"`
		}
		if json.Unmarshal(n.Config, &cfg) == nil {
			called[cfg.Blueprint] = true
		}
	}
	return called
}

// uncalled is a hint on each checked sub blueprint no call node of the main
// blueprint names.
func uncalled(s Set, res Result) {
	called := CalledKeys(s)
	for k, r := range res.Blueprints {
		if k != MainKey && !called[k] {
			r.Warnings = append(r.Warnings, Warning{Location: "graph", Code: CodeUncalled})
			res.Blueprints[k] = r
		}
	}
}

type graphCheck struct {
	main bool
	g    Graph
	// recorded: the whole path has a record node (pathRecords).
	recorded bool
	opts     ValidateOptions
	errs     []FieldError
	warns    []Warning

	byID    map[string]int
	kinds   []nodes.Kind
	configs []nodes.Config
	failed  []bool
	partial []bool
	refOK   []bool
	ports   [][]nodes.Port
	entries []int
	events  []string
	adj     [][]int
	lines   []Edge
	inputs  []nodes.PlainInput
	// callees and broken are only set for the main blueprint; noCallee marks
	// call nodes whose callee issue is already reported, so Bind leaves their
	// inputs alone instead of adding one issue per input.
	callees   map[string]nodes.Signature
	broken    map[string]bool
	noCallee  []bool
	misplaced []bool
	checks    []*llmupstreams.NodeCheck
	vars      condexpr.Scope
	// ran[i][j]: node j runs before node i on every path to i. narrowed[i]:
	// every path to i passes the yes of a quick condition with not_admin
	// ticked. Both are nil for nodes on a cycle or never reached.
	ran      [][]bool
	narrowed []bool
	setter   map[string]int
}

func (c *graphCheck) add(field, code string) {
	c.errs = append(c.errs, FieldError{Field: field, Code: code})
}

func (c *graphCheck) warn(loc, code string) {
	c.warns = append(c.warns, Warning{Location: loc, Code: code})
}

func nodeLoc(id string) string { return "nodes/" + id }

func edgeLoc(e Edge) string { return "edges/" + e.From + "/" + e.Port }

func (c *graphCheck) result() BlueprintResult {
	r := BlueprintResult{Errors: c.errs, Warnings: c.warns, NodeEvents: map[string]string{}, Vars: c.vars}
	if r.Errors == nil {
		r.Errors = []FieldError{}
	}
	if r.Warnings == nil {
		r.Warnings = []Warning{}
	}
	if len(r.Errors) > MaxGraphErrors {
		r.Errors = r.Errors[:MaxGraphErrors]
	}
	for i, ev := range c.events {
		if ev != "" {
			r.NodeEvents[c.g.Nodes[i].ID] = ev
		}
	}
	if r.Vars == nil {
		r.Vars = condexpr.Scope{}
	}
	return r
}

func (c *graphCheck) run(ctx context.Context) error {
	if c.g.Schema != GraphSchemaVersion {
		c.add("graph", CodeSchemaUnsupported)
		return nil
	}
	if len(c.g.Nodes) > nodes.MaxNodes {
		c.add("graph", CodeTooManyNodes)
	}
	idsOK := c.checkNodes()
	c.checkEntries()
	if !idsOK {
		return nil
	}
	c.parseConfigs()
	c.checkEdges()
	c.reach()
	c.eventMixed()
	c.checkCalls()
	for i, n := range c.g.Nodes {
		if c.events[i] == "" && !slices.Contains(c.entries, i) && !c.misplaced[i] && n.Kind != nodes.KindEventSource && n.Kind != nodes.KindStart {
			c.warn(nodeLoc(n.ID), CodeUnreachable)
		}
	}
	if err := c.checkUpstreams(ctx); err != nil {
		return err
	}
	c.buildVars()
	c.paths()
	c.bind()
	c.maybeNil()
	c.configWarnings()
	c.nodeWarnings(ctx)
	return nil
}

// checkNodes is step ①: IDs, names, refs, positions and kinds. It reports
// whether the IDs are unique, without which edges cannot be resolved.
func (c *graphCheck) checkNodes() bool {
	n := len(c.g.Nodes)
	c.byID = map[string]int{}
	c.kinds = make([]nodes.Kind, n)
	c.refOK = make([]bool, n)
	c.misplaced = make([]bool, n)
	ok := true
	names := map[string]bool{}
	refs := map[string]bool{}
	for i, n := range c.g.Nodes {
		loc := nodeLoc(n.ID)
		switch _, dup := c.byID[n.ID]; {
		case !graphIDRe.MatchString(n.ID):
			c.add(loc, CodeIDInvalid)
			ok = false
		case dup:
			// Its locations would name the first node with this ID, so nothing
			// else is reported for it.
			c.add(loc, CodeIDDuplicate)
			ok = false
			continue
		default:
			c.byID[n.ID] = i
		}
		if n.Name != "" {
			switch {
			case !nodes.ValidNodeName(n.Name):
				c.add(loc+"/name", CodeNameInvalid)
			case names[n.Name]:
				c.add(loc+"/name", CodeNameDuplicate)
			default:
				names[n.Name] = true
			}
		}
		if code := nodes.ValidNodeDescription(n.Description); code != "" {
			c.add(loc+"/description", code)
		}
		if n.Ref != "" {
			switch {
			case nodes.IdentProblem(n.Ref) != "":
				c.add(loc+"/ref", CodeRefInvalid)
			case condexpr.Reserved(n.Ref):
				c.add(loc+"/ref", CodeRefReserved)
			case refs[n.Ref]:
				c.add(loc+"/ref", CodeRefDuplicate)
			default:
				refs[n.Ref] = true
				c.refOK[i] = true
			}
		}
		if !validCoord(n.Pos[0]) || !validCoord(n.Pos[1]) {
			c.add(loc+"/pos", CodePositionInvalid)
		}
		info, known := nodes.Info(n.Kind)
		if !known {
			c.add(loc+"/kind", nodes.CodeUnknownValue)
			continue
		}
		if !info.Allowed(!c.main) {
			// A misplaced node is not parsed or bound: whatever else it would
			// report follows from being in the wrong blueprint.
			c.add(loc, CodeKindPlacement)
			c.misplaced[i] = true
			continue
		}
		c.kinds[i], _ = nodes.Get(n.Kind)
	}
	return ok
}

// checkEntries is step ②: the main blueprint has the three event sources at
// their fixed IDs, a sub blueprint exactly one start node.
func (c *graphCheck) checkEntries() {
	if c.main {
		for _, ev := range nodes.EventOrder {
			i, ok := c.byID[ev]
			if !ok || c.g.Nodes[i].Kind != nodes.KindEventSource {
				c.add(nodeLoc(ev), CodeEntryMissing)
				continue
			}
			c.entries = append(c.entries, i)
		}
		for _, n := range c.g.Nodes {
			if n.Kind == nodes.KindEventSource && !slices.Contains(nodes.EventOrder, n.ID) {
				c.add(nodeLoc(n.ID), CodeEntryDuplicate)
			}
		}
		return
	}
	for i, n := range c.g.Nodes {
		if n.Kind != nodes.KindStart {
			continue
		}
		if len(c.entries) > 0 {
			c.add(nodeLoc(n.ID), CodeEntryDuplicate)
			continue
		}
		// Like an event source, the start node is never read by ref name.
		if n.Ref != "" {
			c.add(nodeLoc(n.ID)+"/ref", CodeRefInvalid)
		}
		c.entries = append(c.entries, i)
	}
	if len(c.entries) == 0 {
		c.add("graph", CodeEntryMissing)
	}
}

// parseConfigs is step ③. Kinds without an implementation yet (other than the
// start node, whose only port is known) count as failed, so edges touching
// them are not judged.
func (c *graphCheck) parseConfigs() {
	n := len(c.g.Nodes)
	c.configs = make([]nodes.Config, n)
	c.failed = make([]bool, n)
	c.partial = make([]bool, n)
	c.ports = make([][]nodes.Port, n)
	for i, nd := range c.g.Nodes {
		k := c.kinds[i]
		if k == nil {
			c.failed[i] = true
			continue
		}
		cfg, fes := k.ParseConfig(nd.Config)
		for _, fe := range fes {
			c.nodeError(nd.ID, "config/"+fe.Path, fe)
		}
		c.configs[i], c.failed[i], c.partial[i] = cfg, cfg == nil, len(fes) > 0
		c.ports[i] = k.Ports(cfg)
		if dc, ok := cfg.(*nodes.DecisionConfig); ok {
			c.tightenIdents(nd, dc)
		}
		if sc, ok := cfg.(*nodes.StartConfig); ok && !c.main {
			c.inputs = sc.Inputs
		}
	}
}

func (c *graphCheck) nodeError(id, path string, fe nodes.FieldError) {
	f := strings.TrimSuffix(nodeLoc(id)+"/"+path, "/")
	c.errs = append(c.errs, FieldError{Field: f, Code: fe.Code, From: fe.From, To: fe.To, Param: fe.Param, Detail: fe.Detail})
}

type portKey struct {
	Node string
	Port string
}

// checkEdges is step ④.
func (c *graphCheck) checkEdges() {
	taken := map[portKey]bool{}
	adj := make([][]int, len(c.g.Nodes))
	for _, e := range c.g.Edges {
		loc := edgeLoc(e)
		fi, fok := c.byID[e.From]
		ti, tok := c.byID[e.To]
		if !fok || !tok {
			c.add(loc, CodeEdgeDangling)
			continue
		}
		key := portKey{e.From, e.Port}
		if taken[key] {
			c.add(loc, CodePortDuplicate)
			continue
		}
		taken[key] = true
		if !c.failed[fi] {
			if p, ok := findPort(c.ports[fi], e.Port); !ok || p.Kind != nodes.PortExecOut {
				c.add(loc, CodeEdgeEndpointInvalid)
				continue
			}
		}
		if !c.failed[ti] && !slices.ContainsFunc(c.ports[ti], func(p nodes.Port) bool { return p.Kind == nodes.PortExecIn }) {
			c.add(loc, CodeEdgeEndpointInvalid)
			continue
		}
		adj[fi] = append(adj[fi], ti)
		c.lines = append(c.lines, e)
	}
	onCycle := make([]bool, len(c.g.Nodes))
	markCycles(adj, onCycle)
	for i, n := range c.g.Nodes {
		if onCycle[i] {
			c.add(nodeLoc(n.ID), CodeCycle)
		}
	}
	c.events = make([]string, len(c.g.Nodes))
	c.adj = adj
}

// reach labels every node an entry reaches with the entry's event; the first
// entry in EventOrder wins where lines of two events meet.
func (c *graphCheck) reach() {
	for _, e := range c.entries {
		ev := c.entryEvent(e)
		if ev == "" {
			continue
		}
		seen := make([]bool, len(c.g.Nodes))
		seen[e] = true
		queue := []int{e}
		for len(queue) > 0 {
			u := queue[0]
			queue = queue[1:]
			if c.events[u] == "" {
				c.events[u] = ev
			}
			for _, w := range c.adj[u] {
				if !seen[w] {
					seen[w] = true
					queue = append(queue, w)
				}
			}
		}
	}
}

// eventMixed reports each line that carries a later event into a node an
// earlier event already reached. Because reach lets the earlier event win and
// binds everything downstream to it, only the line where the events meet
// differs on its two ends, so each meeting is reported once and not again
// further down.
func (c *graphCheck) eventMixed() {
	for _, e := range c.lines {
		from, to := c.events[c.byID[e.From]], c.events[c.byID[e.To]]
		if from != "" && to != "" && from != to {
			c.add(edgeLoc(e), CodeEventMixed)
		}
	}
}

func (c *graphCheck) entryEvent(i int) string {
	n := c.g.Nodes[i]
	if c.main {
		return n.ID
	}
	var cfg struct {
		Event string `json:"event"`
	}
	if json.Unmarshal(n.Config, &cfg) != nil || !slices.Contains(nodes.EventOrder, cfg.Event) {
		return ""
	}
	return cfg.Event
}

func (c *graphCheck) parseContext(i int) nodes.ParseContext {
	pctx := nodes.ParseContext{Event: c.events[i], InSub: !c.main, Inputs: c.inputs}
	if c.main && !c.noCallee[i] {
		pctx.Callees = c.callees
	}
	return pctx
}

// checkCalls is step ⑧ apart from the inputs, which Bind checks against the
// callee's signature. Two levels at most needs nothing here: a call node in a
// sub blueprint is already kind_placement.
func (c *graphCheck) checkCalls() {
	c.noCallee = make([]bool, len(c.g.Nodes))
	for i, n := range c.g.Nodes {
		cc, ok := c.configs[i].(*nodes.CallConfig)
		if !ok || !c.main {
			continue
		}
		sig, found := c.callees[cc.Blueprint]
		switch {
		case c.broken[cc.Blueprint]:
			c.add(nodeLoc(n.ID), CodeCalleeBroken)
		case !found:
			c.add(nodeLoc(n.ID)+"/config/blueprint", CodeCalleeMissing)
		case c.events[i] != "" && sig.Event != c.events[i]:
			c.add(nodeLoc(n.ID), CodeCalleeEvent)
		default:
			continue
		}
		c.noCallee[i] = true
	}
}

func (c *graphCheck) checkUpstreams(ctx context.Context) error {
	c.checks = make([]*llmupstreams.NodeCheck, len(c.g.Nodes))
	if c.opts.Checker == nil {
		return nil
	}
	for i := range c.g.Nodes {
		dc, ok := c.configs[i].(*nodes.DecisionConfig)
		if !ok || c.partial[i] || c.events[i] == "" {
			continue
		}
		nc, err := c.opts.Checker.Check(ctx, c.opts.GroupID, dc.LLMUpstream, dc.Model)
		if err != nil {
			return err
		}
		c.checks[i] = &nc
	}
	return nil
}

func (c *graphCheck) buildVars() {
	c.vars = condexpr.Scope{nodes.RootRun: nodes.RunShape}
	c.setter = map[string]int{}
	for i, n := range c.g.Nodes {
		if !c.refOK[i] || c.kinds[i] == nil || c.configs[i] == nil || c.events[i] == "" {
			continue
		}
		protocol := ""
		if _, isDec := c.configs[i].(*nodes.DecisionConfig); isDec && c.checks[i] != nil && c.checks[i].Found {
			protocol = c.checks[i].Protocol
		}
		if sh, ok := c.kinds[i].Shape(c.configs[i], protocol); ok {
			c.vars[n.Ref] = sh
			c.setter[n.Ref] = i
		}
	}
}

// paths is the path analysis behind step ⑦, in topological order over the
// lines from reached nodes. A cycle is already an error, so nodes on or after
// one are left out rather than iterated to a fixed point.
func (c *graphCheck) paths() {
	n := len(c.g.Nodes)
	c.ran, c.narrowed = make([][]bool, n), make([]bool, n)
	in := make([][]Edge, n)
	indeg := make([]int, n)
	for _, e := range c.lines {
		f, t := c.byID[e.From], c.byID[e.To]
		if c.events[f] == "" {
			continue
		}
		in[t] = append(in[t], e)
		indeg[t]++
	}
	var queue []int
	for _, e := range c.entries {
		if c.events[e] != "" && indeg[e] == 0 {
			c.ran[e] = make([]bool, n)
			queue = append(queue, e)
		}
	}
	for len(queue) > 0 {
		u := queue[0]
		queue = queue[1:]
		for _, w := range c.adj[u] {
			indeg[w]--
			if indeg[w] > 0 {
				continue
			}
			ran, nar := make([]bool, n), true
			for j := range ran {
				ran[j] = true
			}
			for _, e := range in[w] {
				f := c.byID[e.From]
				for j := range ran {
					ran[j] = ran[j] && (c.ran[f][j] || j == f)
				}
				nar = nar && (c.narrowed[f] || c.passesNotAdmin(f, e.Port))
			}
			c.ran[w], c.narrowed[w] = ran, nar
			queue = append(queue, w)
		}
	}
}

func (c *graphCheck) passesNotAdmin(i int, port string) bool {
	qc, ok := c.configs[i].(*nodes.QuickConfig)
	return ok && port == nodes.PortYes && c.events[i] == nodes.EventMessage && qc.Items[nodes.QuickNotAdmin]
}

// maybeNil is step ⑦ for data inputs and blueprint variables; evt.sender and
// the like in expressions are condexpr's own expr_maybe_nil, narrowed in scope.
func (c *graphCheck) maybeNil() {
	for i, n := range c.g.Nodes {
		if c.ran[i] == nil || c.configs[i] == nil {
			continue
		}
		pctx := c.parseContext(i)
		// A nil reaching a call node's required input takes the failed port,
		// which is how the main blueprint handles it, so it is no hint.
		call := n.Kind == nodes.KindCallBlueprint
		for _, name := range slices.Sorted(maps.Keys(n.Inputs)) {
			ref := n.Inputs[name].Ref
			loc := nodeLoc(n.ID) + "/inputs/" + name
			if ref == "" || call || c.hasError(loc) {
				continue
			}
			// An optional input takes nil as "not given".
			if p, ok := findPort(c.ports[i], name); ok && !p.Required {
				continue
			}
			info, code := nodes.ResolvePath(pctx, ref)
			if code != "" || !info.Nullable {
				continue
			}
			if c.narrowed[i] && ref == nodes.RootEvt+"."+nodes.VarSender {
				continue
			}
			c.warnOnce(loc, CodeMaybeNil, "")
		}
		rc, ok := c.configs[i].(nodes.RefConfig)
		if !ok {
			continue
		}
		for _, rt := range rc.RefTexts() {
			var refs []condexpr.Ref
			if rt.Template {
				refs, _ = condexpr.TemplateRefs(rt.Text)
			} else {
				refs, _ = condexpr.Refs(rt.Text)
			}
			for _, r := range refs {
				s, ok := c.setter[r.Root]
				if !ok || s == i || c.ran[i][s] {
					continue
				}
				c.warnOnce(nodeLoc(n.ID)+"/config/"+rt.Field, CodeMaybeNil, r.Root)
			}
		}
	}
}

func (c *graphCheck) hasError(loc string) bool {
	return slices.ContainsFunc(c.errs, func(e FieldError) bool { return e.Field == loc })
}

func (c *graphCheck) warnOnce(loc, code, param string) {
	for _, w := range c.warns {
		if w.Location == loc && w.Code == code && w.Param == param {
			return
		}
	}
	c.warns = append(c.warns, Warning{Location: loc, Code: code, Param: param})
}

// bind is step ⑥, only for nodes an entry reaches: a node that never runs is
// not held to the event it would have seen.
func (c *graphCheck) bind() {
	for i, n := range c.g.Nodes {
		if c.events[i] == "" || c.configs[i] == nil {
			continue
		}
		pctx := c.parseContext(i)
		for _, fe := range nodes.Bind(n.Kind, c.configs[i], pctx, n.Inputs) {
			path := fe.Path
			if path != "inputs" && !strings.HasPrefix(path, "inputs/") {
				path = "config/" + path
			}
			c.nodeError(n.ID, path, fe)
		}
		rc, ok := c.configs[i].(nodes.RefConfig)
		if !ok {
			continue
		}
		scope := c.scope(i)
		for _, rt := range rc.RefTexts() {
			c.checkRefText(nodeLoc(n.ID)+"/config/"+rt.Field, rt, scope)
		}
	}
}

func (c *graphCheck) scope(i int) condexpr.Scope {
	scope := nodes.ExprScope(c.parseContext(i))
	if c.narrowed != nil && c.narrowed[i] {
		if evt, ok := scope[nodes.RootEvt]; ok {
			if sh, ok := evt.Fields[nodes.VarSender]; ok {
				fields := maps.Clone(evt.Fields)
				sh.Nullable = false
				fields[nodes.VarSender] = sh
				evt.Fields = fields
				scope[nodes.RootEvt] = evt
			}
		}
	}
	for k, v := range c.vars {
		if _, fixed := scope[k]; !fixed {
			scope[k] = v
		}
	}
	return scope
}

func (c *graphCheck) checkRefText(loc string, rt nodes.RefText, scope condexpr.Scope) {
	var errs, ws []condexpr.Issue
	if rt.Template {
		errs, ws = condexpr.CheckTemplate(rt.Text, scope)
	} else {
		errs, ws, _ = condexpr.Check(rt.Text, scope)
	}
	for _, is := range errs {
		from, to := is.From, is.To
		c.errs = append(c.errs, FieldError{Field: loc, Code: is.Code, From: &from, To: &to, Param: is.Param, Detail: is.Detail})
	}
	for _, is := range ws {
		from, to := is.From, is.To
		c.warns = append(c.warns, Warning{Location: loc, Code: is.Code, From: &from, To: &to, Param: is.Param, Detail: is.Detail})
	}
}

func (c *graphCheck) configWarnings() {
	c.messageEmpty()
	if c.opts.Grants != nil {
		c.grantOff(*c.opts.Grants)
	}
	c.publicPagesInactive()
	if c.main {
		c.imageStorageInactive()
	}
	c.labelsUnrecorded()
	c.kvWarnings()
	c.decisionUnfiltered()
}

// decisionUnfiltered: every admin and bot message and every edit enters the
// main blueprint, so a decision node an event source reaches without a
// condition, quick condition or switch on the way spends an LLM call on each
// of them. Only lines inside this blueprint are followed, not into callees.
func (c *graphCheck) decisionUnfiltered() {
	seen := make([]bool, len(c.g.Nodes))
	var queue []int
	for i, n := range c.g.Nodes {
		if n.Kind == nodes.KindEventSource && c.events[i] != "" {
			seen[i] = true
			queue = append(queue, i)
		}
	}
	for len(queue) > 0 {
		u := queue[0]
		queue = queue[1:]
		for _, w := range c.adj[u] {
			if seen[w] {
				continue
			}
			seen[w] = true
			switch c.g.Nodes[w].Kind {
			case nodes.KindDecision:
				c.warn(nodeLoc(c.g.Nodes[w].ID), CodeDecisionUnfiltered)
			case nodes.KindCondition, nodes.KindQuickCondition, nodes.KindSwitch:
			default:
				queue = append(queue, w)
			}
		}
	}
}

func (c *graphCheck) labelsUnrecorded() {
	if c.recorded {
		return
	}
	for _, n := range c.g.Nodes {
		if n.Kind == nodes.KindAddLabels {
			c.warn(nodeLoc(n.ID), CodeLabelsUnrecorded)
		}
	}
}

func (c *graphCheck) nodeWarnings(ctx context.Context) {
	imagesOn := false
	for _, cfg := range c.configs {
		if en := entryEnrich(cfg); en != nil && en.Images {
			imagesOn = true
		}
	}
	for i, n := range c.g.Nodes {
		if c.configs[i] == nil || c.events[i] == "" {
			continue
		}
		if _, ok := c.configs[i].(*nodes.DecisionConfig); ok {
			c.upstreamFindings(nodeLoc(n.ID), c.checks[i], imagesOn)
			continue
		}
		for _, w := range c.kinds[i].Warnings(ctx, c.opts.Checker, c.opts.GroupID, c.configs[i]) {
			c.warn(nodeLoc(n.ID), w.Code)
		}
	}
}

func (c *graphCheck) upstreamFindings(loc string, nc *llmupstreams.NodeCheck, imagesOn bool) {
	if nc == nil {
		return
	}
	switch {
	case !nc.Found:
		c.add(loc+"/config/llm_upstream", CodeLLMUpstreamNotFound)
	case !nc.PresetFound:
		c.add(loc+"/config/model/preset_id", CodePresetNotFound)
	case nc.Reason != "":
		c.warn(loc, nc.Reason)
	}
	if imagesOn && nc.Found && nc.PresetFound && !nc.AllowImages {
		c.warn(loc+"/config/llm_upstream", llmupstreams.ReasonImagesNotAllowed)
	}
}

func (c *graphCheck) kvWarnings() {
	for i, n := range c.g.Nodes {
		kc, ok := c.configs[i].(*nodes.KVConfig)
		if !ok || kc.Op == "" {
			continue
		}
		loc := nodeLoc(n.ID) + "/config/key"
		if c.opts.KVDisabled {
			c.warn(loc, CodeGroupKVDisabled)
		}
		kinds, _ := condexpr.TemplateKinds(kc.Key, c.scope(i))
		for _, k := range kinds {
			if k != condexpr.KindNumber && k != condexpr.KindBool {
				c.warn(loc, CodeKVKeyFreeText)
				break
			}
		}
	}
}

func (c *graphCheck) messageEmpty() {
	for i, n := range c.g.Nodes {
		sc, ok := c.configs[i].(*nodes.SendMessageConfig)
		if !ok || strings.TrimSpace(sc.Text) != "" || sc.MentionAdmins || len(sc.Mentions) > 0 {
			continue
		}
		if _, mentioned := n.Inputs[nodes.PortMention]; mentioned {
			continue
		}
		c.warn(nodeLoc(n.ID)+"/config/text", CodeMessageEmpty)
	}
}

func (c *graphCheck) grantOff(gs grants.Set) {
	var records []Warning
	for i, n := range c.g.Nodes {
		if rc, ok := c.configs[i].(*nodes.RecordSinkConfig); ok && rc.ImageStorage == nodes.ImageStorageStored && !gs.ImageStorage {
			records = append(records, Warning{Location: nodeLoc(n.ID) + "/config/image_storage", Code: CodeGrantOff, Param: string(grants.ImageStorage)})
		}
		en := entryEnrich(c.configs[i])
		if en == nil {
			continue
		}
		for _, sw := range sourceSwitches {
			if *sw.on(en) && !granted(gs, sw.item) {
				c.warns = append(c.warns, Warning{Location: nodeLoc(n.ID) + "/config/enrich/" + string(sw.item), Code: CodeGrantOff, Param: string(sw.item)})
			}
		}
	}
	c.warns = append(c.warns, records...)
}

func (c *graphCheck) imageStorageInactive() {
	for _, cfg := range c.configs {
		if sc, ok := cfg.(*nodes.EventSourceConfig); ok && sc.Enrich.Images && slices.Contains(nodes.Events[sc.Event].Enrich, nodes.EnrichImages) {
			return
		}
	}
	for i, n := range c.g.Nodes {
		if rc, ok := c.configs[i].(*nodes.RecordSinkConfig); ok && rc.ImageStorage == nodes.ImageStorageStored {
			c.warn(nodeLoc(n.ID)+"/config/image_storage", CodeImageStorageInactive)
		}
	}
}

func (c *graphCheck) publicPagesInactive() {
	for i, n := range c.g.Nodes {
		if en := entryEnrich(c.configs[i]); en != nil && en.PublicPages && !en.References {
			c.warn(nodeLoc(n.ID)+"/config/enrich/public_pages", CodePublicPagesInactive)
		}
	}
}

// The stricter question/option ID rules live here instead of in ParseConfig:
// the runner calls ParseConfig on every step, so tightening it there would
// stop versions saved under the old rules from executing at all.
func (c *graphCheck) tightenIdents(n GraphNode, dc *nodes.DecisionConfig) {
	base := nodeLoc(n.ID) + "/config/questions/"
	for i, q := range dc.Questions {
		qp := base + strconv.Itoa(i)
		if nodes.IdentProblem(q.Name) != "" {
			c.add(qp+"/name", nodes.CodeInvalidChars)
		}
		for j, o := range q.Options {
			op := qp + "/options/" + strconv.Itoa(j) + "/name"
			switch {
			case nodes.IdentProblem(o.Name) != "":
				c.add(op, nodes.CodeInvalidChars)
			case o.Name == reservedOption:
				c.add(op, CodeReserved)
			}
		}
	}
}

func findPort(ps []nodes.Port, name string) (nodes.Port, bool) {
	for _, p := range ps {
		if p.Name == name {
			return p, true
		}
	}
	return nodes.Port{}, false
}

func markCycles(adj [][]int, onCycle []bool) {
	const (
		white = iota
		gray
		black
	)
	color := make([]int, len(adj))
	var stack []int
	var visit func(int)
	visit = func(u int) {
		color[u] = gray
		stack = append(stack, u)
		for _, w := range adj[u] {
			switch color[w] {
			case white:
				visit(w)
			case gray:
				for _, s := range slices.Backward(stack) {
					onCycle[s] = true
					if s == w {
						break
					}
				}
			}
		}
		stack = stack[:len(stack)-1]
		color[u] = black
	}
	for i := range adj {
		if color[i] == white {
			visit(i)
		}
	}
}

func validCoord(f float64) bool {
	return !math.IsNaN(f) && !math.IsInf(f, 0) && math.Abs(f) <= maxPosition
}

func entryEnrich(cfg nodes.Config) *nodes.Enrich {
	switch c := cfg.(type) {
	case *nodes.EventSourceConfig:
		return &c.Enrich
	case *nodes.StartConfig:
		return &c.Enrich
	}
	return nil
}
