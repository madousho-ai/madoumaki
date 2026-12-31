package blueprint

import "strings"

const (
	ReasonInvalidInput = "invalid_input"
	ReasonGraphInvalid = "graph_invalid"
	ReasonLimit        = "limit"
	ReasonBaseGone     = "base_gone"
	ReasonConflict     = "conflict"
	ReasonHeadMoved    = "head_moved"
)

const CodeMismatch = "mismatch"

type FieldError struct {
	Field  string
	Code   string
	From   *int   `json:"from,omitempty"`
	To     *int   `json:"to,omitempty"`
	Param  string `json:"param,omitempty"`
	Detail string `json:"detail,omitempty"`
}

type OpError struct {
	Reason string
	Fields []FieldError
	Msg    string
	// Issues is the whole check result behind graph_invalid, grouped by blueprint key.
	Issues *Result
	// Workspace is the old state behind a restore's graph_invalid, or the half-merged workspace behind a
	// commit's conflict.
	Workspace *WorkspaceBody
	// Merge is set on a commit's conflict when the merge with the head left conflicts or did not pass the
	// check (contracts/commits.md §3.4).
	Merge *MergeConflict
}

type MergeConflict struct {
	Head      *HeadView
	Conflicts []Conflict
	Renamed   []Renamed
}

func (e *OpError) Error() string {
	var b strings.Builder
	b.WriteString(e.Reason)
	if e.Msg != "" {
		b.WriteString(": ")
		b.WriteString(e.Msg)
	}
	for _, f := range e.Fields {
		b.WriteString(" [")
		b.WriteString(f.Field)
		b.WriteString(" ")
		b.WriteString(f.Code)
		b.WriteString("]")
	}
	return b.String()
}

// The sentinels are *OpError values so the HTTP layer maps them by Reason like
// every other OpError; compare with errors.Is, never by Reason alone.
var (
	ErrBaseGone  error = &OpError{Reason: ReasonBaseGone}
	ErrConflict  error = &OpError{Reason: ReasonConflict}
	ErrHeadMoved error = &OpError{Reason: ReasonHeadMoved}
)
