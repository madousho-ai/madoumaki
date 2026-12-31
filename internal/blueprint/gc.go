package blueprint

import "context"

const GCErrorInternal = "internal"

type GCResult struct {
	GroupID int64
	Title   string
	Deleted int
	Error   *string
}

func (s *Service) PreviewGC(context.Context, int64) (int, error) { return 0, ErrNotImplemented }

func (s *Service) RunGC(context.Context, int64) (int, error) { return 0, ErrNotImplemented }

func (s *Service) PreviewAllGC(context.Context) (groups, versions int, err error) {
	return 0, 0, ErrNotImplemented
}

func (s *Service) RunAllGC(context.Context) ([]GCResult, error) { return nil, ErrNotImplemented }
