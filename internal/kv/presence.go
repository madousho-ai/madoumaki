package kv

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

const (
	// EditorStale is how long an editor's last report counts (research R16): reports come every 30
	// seconds, so one missed report does not hide an editor.
	EditorStale = 60 * time.Second
	editorsTTL  = 120 * time.Second
)

func BlueprintEditorsKey(groupID int64) string {
	return "mdm:bp:editors:" + strconv.FormatInt(groupID, 10)
}

// Editor is one browser tab with the blueprint editor of a group open.
type Editor struct {
	UserID int64
	Tab    string
	// Open is the key of the blueprint the tab shows, empty when none.
	Open  string
	Dirty []string
	At    time.Time
}

type editorEntry struct {
	Open  string   `json:"open"`
	Dirty []string `json:"dirty"`
	At    int64    `json:"at"`
}

// ReportEditor records the tab's state and returns every editor of the group still fresh at now, the
// tab itself included. Entries older than EditorStale are deleted as they are read. now comes from the
// caller's clock, not Valkey's, so the staleness rule follows an injected clock.
func (s *Store) ReportEditor(ctx context.Context, groupID int64, e Editor, now time.Time) ([]Editor, error) {
	key := BlueprintEditorsKey(groupID)
	dirty := e.Dirty
	if dirty == nil {
		dirty = []string{}
	}
	b, err := json.Marshal(editorEntry{Open: e.Open, Dirty: dirty, At: now.Unix()})
	if err != nil {
		return nil, err
	}
	field := strconv.FormatInt(e.UserID, 10) + ":" + e.Tab
	p := s.c.TxPipeline()
	p.HSet(ctx, key, field, b)
	p.Expire(ctx, key, editorsTTL)
	all := p.HGetAll(ctx, key)
	if _, err := p.Exec(ctx); err != nil {
		return nil, err
	}
	var out []Editor
	var stale []string
	for f, v := range all.Val() {
		user, tab, ok := strings.Cut(f, ":")
		id, err := strconv.ParseInt(user, 10, 64)
		var en editorEntry
		if !ok || err != nil || json.Unmarshal([]byte(v), &en) != nil {
			stale = append(stale, f)
			continue
		}
		at := time.Unix(en.At, 0)
		if now.Sub(at) > EditorStale {
			stale = append(stale, f)
			continue
		}
		if en.Dirty == nil {
			en.Dirty = []string{}
		}
		out = append(out, Editor{UserID: id, Tab: tab, Open: en.Open, Dirty: en.Dirty, At: at.UTC()})
	}
	if len(stale) > 0 {
		if err := s.c.HDel(ctx, key, stale...).Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}
