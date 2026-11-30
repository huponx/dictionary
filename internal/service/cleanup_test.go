package service

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/huponx/dictionary/internal/store"
	"github.com/huponx/gocommon/tasks"
	dictionaryv1 "github.com/huponx/protogen/go/dictionary/v1"
)

func TestRunCleanupReturnsAtOnceWithTheRequest(t *testing.T) {
	st := newFakeStore()
	s := newService(st, &fakeDecks{})
	if g, err := s.GetCleanupStatus(userCtx(), &dictionaryv1.GetCleanupStatusRequest{}); err != nil || g.Run.Status != "" {
		t.Fatalf("before any request: %+v, %v", g, err)
	}
	r, err := s.RunCleanup(userCtx(), &dictionaryv1.RunCleanupRequest{})
	if err != nil || r.Run.Status != "pending" || r.Run.RequestedAt != 1000 || r.Run.FinishedAt != 0 {
		t.Fatalf("request: %+v, %v", r, err)
	}
	// asked again while pending: the same request stays
	if r2, err := s.RunCleanup(userCtx(), &dictionaryv1.RunCleanupRequest{}); err != nil || r2.Run.Status != "pending" {
		t.Fatalf("second request: %+v, %v", r2, err)
	}
	// what the worker recorded comes back through the status
	st.tasks[TaskCleanup] = store.Task{Kind: TaskCleanup, Status: tasks.Done,
		Result: json.RawMessage(`{"words":3,"images":2,"audio":1,"orphan_images":4,"orphan_audio":5}`)}
	g, err := s.GetCleanupStatus(userCtx(), &dictionaryv1.GetCleanupStatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if x := g.Run; x.Status != "done" || x.Words != 3 || x.Images != 2 || x.Audio != 1 || x.OrphanImages != 4 || x.OrphanAudio != 5 {
		t.Fatalf("status: %+v", x)
	}
}

func TestRunCleanupForceIsItsOwnKindAndOnlyOneRunsAtOnce(t *testing.T) {
	st := newFakeStore()
	s := newService(st, &fakeDecks{})
	r, err := s.RunCleanup(userCtx(), &dictionaryv1.RunCleanupRequest{Force: true})
	if err != nil || r.Run.Status != "pending" || !r.Run.Force {
		t.Fatalf("forced request: %+v, %v", r, err)
	}
	if _, ok := st.tasks[TaskCleanupForce]; !ok {
		t.Fatalf("the forced cleanup is not its own kind: %+v", st.tasks)
	}
	// a plain request while the forced one is pending changes nothing and says it is the forced one
	r2, err := s.RunCleanup(userCtx(), &dictionaryv1.RunCleanupRequest{})
	if err != nil || r2.Run.Status != "pending" || !r2.Run.Force {
		t.Fatalf("plain request while forced is pending: %+v, %v", r2, err)
	}
	if _, ok := st.tasks[TaskCleanup]; ok {
		t.Fatal("a second cleanup was requested while one is pending")
	}
	// done: the next request may be plain, and the status is the newest of the two kinds
	st.tasks[TaskCleanupForce] = store.Task{Kind: TaskCleanupForce, Status: tasks.Done, RequestedAt: time.Unix(900, 0)}
	r3, err := s.RunCleanup(userCtx(), &dictionaryv1.RunCleanupRequest{})
	if err != nil || r3.Run.Status != "pending" || r3.Run.Force {
		t.Fatalf("plain request after the forced one: %+v, %v", r3, err)
	}
	g, err := s.GetCleanupStatus(userCtx(), &dictionaryv1.GetCleanupStatusRequest{})
	if err != nil || g.Run.Force || g.Run.RequestedAt != 1000 {
		t.Fatalf("status is not the newest request: %+v, %v", g, err)
	}
}
