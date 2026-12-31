package records

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/madousho-ai/madoumaki/internal/store"
)

// SubTraceID names a sub-blueprint's temporary execution log. Task IDs are hex, so the last '-'
// always separates the blueprint ID; the main blueprint's log is named by the task ID alone.
func SubTraceID(taskID string, blueprintID int64) string {
	return fmt.Sprintf("%s-%d", taskID, blueprintID)
}

func TaskOfTrace(traceID string) string {
	i := strings.LastIndexByte(traceID, '-')
	if i <= 0 {
		return traceID
	}
	if bp, err := strconv.ParseInt(traceID[i+1:], 10, 64); err != nil || bp <= 0 {
		return traceID
	}
	return traceID[:i]
}

func (s *Service) FindByTrace(ctx context.Context, groupID int64, traceID string) (int64, error) {
	task := TaskOfTrace(traceID)
	if task == "" {
		return 0, store.ErrNotFound
	}
	return store.RecordByTask(ctx, s.o.DB, groupID, task)
}
