package store

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/mouloud/upwork-tracker/internal/model"
)

func TestBoltStore_IsNew_ReturnsTrue(t *testing.T) {
	s := newTestStore(t)
	defer s.Close()

	isNew, err := s.IsNew(context.Background(), "job-1")
	if err != nil {
		t.Fatal(err)
	}
	if !isNew {
		t.Error("expected IsNew to return true for unseen job")
	}
}

func TestBoltStore_MarkProcessed_Then_IsNew_ReturnsFalse(t *testing.T) {
	s := newTestStore(t)
	defer s.Close()

	job := model.Job{ID: "job-1", Title: "Test Job"}
	if err := s.MarkProcessed(context.Background(), "job-1", job); err != nil {
		t.Fatal(err)
	}

	isNew, err := s.IsNew(context.Background(), "job-1")
	if err != nil {
		t.Fatal(err)
	}
	if isNew {
		t.Error("expected IsNew to return false after MarkProcessed")
	}
}

func TestBoltStore_PersistenceAfterClose(t *testing.T) {
	path := t.TempDir() + "/test.db"

	s1, err := NewBoltStore(path)
	if err != nil {
		t.Fatal(err)
	}

	job := model.Job{ID: "persist-1", Title: "Persist Job"}
	if err := s1.MarkProcessed(context.Background(), "persist-1", job); err != nil {
		t.Fatal(err)
	}
	s1.Close()

	s2, err := NewBoltStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()

	isNew, err := s2.IsNew(context.Background(), "persist-1")
	if err != nil {
		t.Fatal(err)
	}
	if isNew {
		t.Error("expected IsNew to return false after reopening store")
	}
}

func TestBoltStore_ConcurrentAccess(t *testing.T) {
	s := newTestStore(t)
	defer s.Close()

	var wg sync.WaitGroup
	concurrency := 50

	ctx := context.Background()

	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			id := "concurrent-" + string(rune('0'+n%10))
			_, _ = s.IsNew(ctx, id)
		}(i)
	}
	wg.Wait()

	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			id := "mark-" + string(rune('0'+n%10))
			job := model.Job{ID: id, Title: "Concurrent", PostedAt: time.Now()}
			_ = s.MarkProcessed(ctx, id, job)
		}(i)
	}
	wg.Wait()
}

func TestBoltStore_InvalidPath(t *testing.T) {
	_, err := NewBoltStore("/nonexistent/dir/store.db")
	if err == nil {
		t.Fatal("expected error for invalid path")
	}
}

func TestBoltStore_ContextCanceled(t *testing.T) {
	s := newTestStore(t)
	defer s.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := s.IsNew(ctx, "job-1")
	if err == nil {
		t.Error("expected error for canceled context")
	}

	err = s.MarkProcessed(ctx, "job-1", model.Job{ID: "job-1"})
	if err == nil {
		t.Error("expected error for canceled context")
	}
}

func TestBoltStore_DifferentJobs(t *testing.T) {
	s := newTestStore(t)
	defer s.Close()

	ctx := context.Background()

	job1 := model.Job{ID: "job-a", Title: "Job A"}
	if err := s.MarkProcessed(ctx, "job-a", job1); err != nil {
		t.Fatal(err)
	}

	isNew, err := s.IsNew(ctx, "job-b")
	if err != nil {
		t.Fatal(err)
	}
	if !isNew {
		t.Error("different job ID should still be new")
	}
}

func newTestStore(t *testing.T) *BoltStore {
	t.Helper()
	path := t.TempDir() + "/test.db"
	s, err := NewBoltStore(path)
	if err != nil {
		t.Fatalf("NewBoltStore: %v", err)
	}
	return s
}
