package intake

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"time"

	"gorm.io/gorm"

	"github.com/madousho-ai/madoumaki/internal/groups"
	"github.com/madousho-ai/madoumaki/internal/kv"
	"github.com/madousho-ai/madoumaki/internal/material"
	"github.com/madousho-ai/madoumaki/internal/queue"
	"github.com/madousho-ai/madoumaki/internal/store"
)

const (
	ReasonNotServing    = "not_serving"
	ReasonMainDisabled  = "main_disabled"
	ReasonNotWired      = "not_wired"
	ReasonDuplicate     = "duplicate"
	ReasonStageFailed   = "stage_failed"
	ReasonEnqueueFailed = "enqueue_failed"
)

const TriggerAuto = "auto"

type Source struct {
	BotID int64
}

type Accepter interface {
	Accept(ctx context.Context, src Source, chatID int64, snap material.Snapshot) error
}

type Groups interface {
	ServiceState(ctx context.Context, g *store.Group) (groups.ServiceState, error)
}

type Options struct {
	DB         *gorm.DB
	KV         *kv.Store
	Queue      queue.Queue
	Groups     Groups
	Clock      func() time.Time
	StagingTTL time.Duration
	DedupTTL   time.Duration
	Timeout    time.Duration
	Log        *slog.Logger
}

type Staged struct {
	Snapshot   material.Snapshot `json:"snapshot"`
	AcceptedAt time.Time         `json:"accepted_at"`
}

type Service struct {
	o Options
}

func New(o Options) *Service {
	if o.Clock == nil {
		o.Clock = time.Now
	}
	if o.StagingTTL == 0 {
		o.StagingTTL = time.Hour
	}
	if o.DedupTTL == 0 {
		o.DedupTTL = 24 * time.Hour
	}
	if o.Timeout == 0 {
		o.Timeout = 5 * time.Second
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	return &Service{o: o}
}

func (s *Service) Accept(ctx context.Context, src Source, chatID int64, snap material.Snapshot) error {
	// Accept runs inside the bot's per-group update queue; a slow call backs up into update polling, so it bounds itself.
	ctx, cancel := context.WithTimeout(ctx, s.o.Timeout)
	defer cancel()

	var seen string
	evID, ok := EventID(snap)
	if !ok {
		return nil
	}
	g, err := store.GetGroupByChatID(ctx, s.o.DB, chatID)
	if errors.Is(err, store.ErrNotFound) {
		s.drop(chatID, 0, evID, ReasonNotServing)
		return nil
	}
	if err != nil {
		return err
	}
	st, err := s.o.Groups.ServiceState(ctx, g)
	if err != nil {
		return err
	}
	if !st.Serving || st.BotID != src.BotID {
		s.drop(chatID, g.ID, evID, ReasonNotServing)
		return nil
	}

	// Checked before wiring: while disabled every event reports main_disabled, and none is run later.
	if g.MainBlueprintDisabled {
		s.drop(chatID, g.ID, evID, ReasonMainDisabled)
		return nil
	}
	wired, err := s.wired(ctx, g, snap.Event)
	if err != nil {
		return err
	}
	if !wired {
		s.drop(chatID, g.ID, evID, ReasonNotWired)
		return nil
	}

	switch {
	case snap.JoinRequest != nil:
		seen = kv.SeenJoinRequestKey(g.ID, snap.JoinRequest.Applicant.ID, int64(snap.JoinRequest.Date))
	case snap.Join != nil:
		seen = kv.SeenJoinKey(g.ID, snap.Join.Member.ID, int64(snap.Join.Date))
	default:
		seen = kv.SeenMsgKey(g.ID, st.BotID, int64(snap.Message.ID), contentKey(snap.Message))
	}

	fresh, err := s.o.KV.SetNX(ctx, seen, s.o.DedupTTL)
	if err != nil {
		return err
	}
	if !fresh {
		s.drop(chatID, g.ID, evID, ReasonDuplicate)
		return nil
	}

	taskID, err := newTaskID()
	if err == nil {
		var raw []byte
		raw, err = json.Marshal(Staged{Snapshot: snap, AcceptedAt: s.o.Clock().UTC().Truncate(time.Millisecond)})
		if err == nil {
			err = s.o.KV.SetJSON(ctx, kv.TaskKey(taskID), raw, s.o.StagingTTL)
		}
	}
	if err != nil {
		s.fail(ctx, seen, g.ID, evID, ReasonStageFailed, err)
		return nil
	}
	payload, err := json.Marshal(queue.EventPayload{TaskID: taskID, GroupID: g.ID, Trigger: TriggerAuto, BotID: st.BotID, Epoch: st.Epoch})
	if err == nil {
		err = s.o.Queue.Enqueue(ctx, queue.Task{ID: taskID, Type: queue.TaskTypeEvent, Payload: payload})
	}
	if err != nil {
		s.fail(ctx, seen, g.ID, evID, ReasonEnqueueFailed, err)
	}
	return nil
}

// contentKey names what a message says rather than when it was edited: Telegram also sends
// edited_message with a fresh edit_date when someone only reacts to the message, and that must not
// run the blueprint again. file_id is left out because it can differ for the same file.
func contentKey(m *material.Message) string {
	media := make([]material.Media, len(m.Media))
	for i, md := range m.Media {
		md.Files = slices.Clone(md.Files)
		for j := range md.Files {
			md.Files[j].FileID = ""
		}
		media[i] = md
	}
	raw, _ := json.Marshal(struct {
		Text            material.OptString  `json:"text"`
		Entities        []material.Entity   `json:"entities"`
		Caption         material.OptString  `json:"caption"`
		CaptionEntities []material.Entity   `json:"caption_entities"`
		Media           []material.Media    `json:"media"`
		Buttons         [][]material.Button `json:"buttons"`
	}{m.Text, m.Entities, m.Caption, m.CaptionEntities, media, m.Buttons})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:12])
}

// EventID is the ID drop logs identify an event by: the message ID, or the joining / applying user's ID.
func EventID(snap material.Snapshot) (int64, bool) {
	switch {
	case snap.Event == material.EventMessage && snap.Message != nil:
		return int64(snap.Message.ID), true
	case snap.Event == material.EventMemberJoin && snap.Join != nil:
		return snap.Join.Member.ID, true
	case snap.Event == material.EventJoinRequest && snap.JoinRequest != nil:
		return snap.JoinRequest.Applicant.ID, true
	}
	return 0, false
}

// wired reports whether the head commit's main blueprint has anything after this event's source; the
// commit stores that list so intake needs no graph.
func (s *Service) wired(ctx context.Context, g *store.Group, event string) (bool, error) {
	if g.HeadCommitID == nil {
		return false, nil
	}
	c, _, err := store.GetCommit(ctx, s.o.DB, g.ID, *g.HeadCommitID)
	if err != nil {
		return false, err
	}
	var events []string
	if err := json.Unmarshal([]byte(c.WiredEvents), &events); err != nil {
		return false, err
	}
	return slices.Contains(events, event), nil
}

func (s *Service) drop(chatID, groupID, eventID int64, reason string) {
	s.o.Log.Debug("intake dropped event", "chat_id", chatID, "group_id", groupID, "event_id", eventID, "reason", reason)
}

func (s *Service) fail(ctx context.Context, seen string, groupID, eventID int64, reason string, err error) {
	if derr := s.o.KV.Del(context.WithoutCancel(ctx), seen); derr != nil {
		s.o.Log.WarnContext(ctx, "intake release dedup key failed", "group_id", groupID, "event_id", eventID, "err", derr)
	}
	s.o.Log.WarnContext(ctx, "intake failed", "group_id", groupID, "event_id", eventID, "step", reason, "err", err)
}

func newTaskID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
