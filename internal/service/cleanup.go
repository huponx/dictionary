package service

import (
	"context"
	"encoding/json"
	"time"

	"github.com/huponx/dictionary/internal/store"
	"github.com/huponx/gocommon/logging"
	"github.com/huponx/gocommon/tasks"
	dictionaryv1 "github.com/huponx/protogen/go/dictionary/v1"
	"go.uber.org/zap"
)

// TaskCleanup is the kind of the task that runs the cleanup of dictionary-worker now (table async_tasks, gocommon/tasks).
const TaskCleanup = "cleanup"

// TaskCleanupForce is the same cleanup without waiting for the retention (RunCleanupRequest.force). It is a kind of
// its own, so the table and the package tasks need no parameter; the two never run at once (see RunCleanup).
const TaskCleanupForce = "cleanup-force"

// CleanupResult is what a cleanup task deleted, the JSON in the result of its row.
type CleanupResult struct {
	Words        int64 `json:"words"`
	Images       int   `json:"images"`
	Audio        int   `json:"audio"`
	OrphanImages int   `json:"orphan_images"`
	OrphanAudio  int   `json:"orphan_audio"`
}

func unixOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

func cleanupRun(ctx context.Context, t store.Task) *dictionaryv1.CleanupRun {
	force := t.Kind == TaskCleanupForce
	var r CleanupResult
	if len(t.Result) > 0 {
		if err := json.Unmarshal(t.Result, &r); err != nil {
			// the counts are lost, the state is not
			logging.FromCtx(ctx).Warn("decode cleanup result", zap.Error(err))
		}
	}
	return &dictionaryv1.CleanupRun{
		Status: t.Status, RequestedAt: unixOrZero(t.RequestedAt), StartedAt: unixOrZero(t.StartedAt), FinishedAt: unixOrZero(t.FinishedAt),
		Words: r.Words, Images: int32(r.Images), Audio: int32(r.Audio),
		OrphanImages: int32(r.OrphanImages), OrphanAudio: int32(r.OrphanAudio), Error: t.Error, Force: force,
	}
}

// latestCleanup is the newest request of the two kinds of cleanup (forced or not); empty when none was asked for.
func (s *Service) latestCleanup(ctx context.Context) (store.Task, error) {
	var latest store.Task
	for _, kind := range []string{TaskCleanup, TaskCleanupForce} {
		t, err := s.store.TaskStatus(ctx, kind)
		if err != nil {
			return store.Task{}, err
		}
		if t.Status != "" && (latest.Status == "" || t.RequestedAt.After(latest.RequestedAt)) {
			t.Kind = kind
			latest = t
		}
	}
	return latest, nil
}

// RunCleanup asks dictionary-worker to run its cleanup now and returns at once; the worker takes the request within
// seconds (package tasks). A request that is pending or running already stays, forced or not: two cleanups never run
// at once. With force the retention is not waited for (cleanup.Cleaner.TaskForce).
func (s *Service) RunCleanup(ctx context.Context, req *dictionaryv1.RunCleanupRequest) (*dictionaryv1.RunCleanupResponse, error) {
	cur, err := s.latestCleanup(ctx)
	if err != nil {
		return nil, internal(ctx, "request cleanup", err)
	}
	if cur.Status == tasks.Pending || cur.Status == tasks.Running {
		return &dictionaryv1.RunCleanupResponse{Run: cleanupRun(ctx, cur)}, nil
	}
	kind := TaskCleanup
	if req.GetForce() {
		kind = TaskCleanupForce
	}
	t, _, err := s.store.RequestTask(ctx, kind)
	if err != nil {
		return nil, internal(ctx, "request cleanup", err)
	}
	t.Kind = kind
	return &dictionaryv1.RunCleanupResponse{Run: cleanupRun(ctx, t)}, nil
}

// GetCleanupStatus returns the latest cleanup that was asked for.
func (s *Service) GetCleanupStatus(ctx context.Context, _ *dictionaryv1.GetCleanupStatusRequest) (*dictionaryv1.GetCleanupStatusResponse, error) {
	t, err := s.latestCleanup(ctx)
	if err != nil {
		return nil, internal(ctx, "cleanup status", err)
	}
	return &dictionaryv1.GetCleanupStatusResponse{Run: cleanupRun(ctx, t)}, nil
}
