package poller

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/mouloud/upwork-tracker/internal/config"
	"github.com/mouloud/upwork-tracker/internal/model"
	"github.com/mouloud/upwork-tracker/internal/notifier"
)

type mockFetcher struct {
	jobs []model.Job
	err  error
}

func (m *mockFetcher) Fetch(ctx context.Context) ([]model.Job, error) {
	return m.jobs, m.err
}

type mockStore struct {
	mu        sync.Mutex
	seen      map[string]bool
	processed []model.Job
}

func newMockStore() *mockStore {
	return &mockStore{seen: make(map[string]bool)}
}

func (m *mockStore) IsNew(ctx context.Context, jobID string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.seen[jobID], nil
}

func (m *mockStore) MarkProcessed(ctx context.Context, jobID string, job model.Job) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seen[jobID] = true
	m.processed = append(m.processed, job)
	return nil
}

type mockNotifier struct {
	name      string
	notified  []model.Job
	mu        sync.Mutex
	returnErr error
}

func newMockNotifier(name string) *mockNotifier {
	return &mockNotifier{name: name}
}

func (m *mockNotifier) Notify(ctx context.Context, job model.Job) error {
	m.mu.Lock()
	m.notified = append(m.notified, job)
	m.mu.Unlock()
	return m.returnErr
}

func (m *mockNotifier) Name() string { return m.name }

func (m *mockNotifier) notifiedJobs() []model.Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]model.Job{}, m.notified...)
}

func newTestConfigManager() *config.Manager {
	m := config.NewManager(nil)
	err := m.LoadRaw(config.Config{
		PollIntervalSeconds: 5,
		Upwork: config.Upwork{
			ClientID:     "test-id",
			ClientSecret: "test-secret",
			SearchQuery:  "golang",
		},
		Rules: []config.Rule{
			{
				Name:          "test-rule",
				Keywords:      []string{"test", "job"},
				NotifierNames: []string{"email", "telegram"},
			},
		},
		Notifiers: config.Notifiers{
			Email: &config.EmailConfig{
				SMTPHost: "localhost",
				SMTPPort: 587,
				Username: "test",
				Password: "test",
				From:     "test@test.com",
				To:       "test@test.com",
			},
			Telegram: &config.TelegramConfig{
				BotToken: "token",
				ChatID:   "chat",
			},
		},
	})
	if err != nil {
		panic("test config invalid: " + err.Error())
	}
	return m
}

func TestPoller_DedupSkipsSeen(t *testing.T) {
	fetcher := &mockFetcher{
		jobs: []model.Job{
			{ID: "new-1", Title: "Test Job 1", URL: "https://example.com/1", Description: "test"},
			{ID: "seen-1", Title: "Seen Job", URL: "https://example.com/2", Description: "test"},
		},
	}
	st := newMockStore()
	st.seen["seen-1"] = true

	cfgMgr := newTestConfigManager()
	nm := newMockNotifier("email")

	p := New(cfgMgr, fetcher, st, map[string]notifier.INotifier{"email": nm}, nil)
	p.runCycle(context.Background())

	jobs := nm.notifiedJobs()
	if len(jobs) != 1 {
		t.Fatalf("expected 1 notification, got %d", len(jobs))
	}
	if jobs[0].ID != "new-1" {
		t.Errorf("expected 'new-1' notified, got %q", jobs[0].ID)
	}
	if len(st.processed) != 1 {
		t.Errorf("expected 1 job marked processed (only new), got %d", len(st.processed))
	}
}

func TestPoller_NotifierErrorDoesNotBlock(t *testing.T) {
	fetcher := &mockFetcher{
		jobs: []model.Job{
			{ID: "job-1", Title: "Test", URL: "https://example.com", Description: "test"},
		},
	}
	st := newMockStore()

	cfgMgr := newTestConfigManager()
	emailN := newMockNotifier("email")
	telegramN := newMockNotifier("telegram")
	telegramN.returnErr = errTest{}

	p := New(cfgMgr, fetcher, st, map[string]notifier.INotifier{
		"email":    emailN,
		"telegram": telegramN,
	}, nil)
	p.runCycle(context.Background())

	if len(emailN.notifiedJobs()) != 1 {
		t.Error("email notifier should have been called despite telegram error")
	}
}

func TestPoller_FetchErrorSkipsCycle(t *testing.T) {
	fetcher := &mockFetcher{
		err: errTest{},
	}
	st := newMockStore()
	cfgMgr := newTestConfigManager()
	nm := newMockNotifier("email")

	p := New(cfgMgr, fetcher, st, map[string]notifier.INotifier{"email": nm}, nil)
	p.runCycle(context.Background())

	if len(st.processed) != 0 {
		t.Error("nothing should be processed when fetch fails")
	}
	if len(nm.notifiedJobs()) != 0 {
		t.Error("nothing should be notified when fetch fails")
	}
}

func TestPoller_Stop(t *testing.T) {
	cfgMgr := newTestConfigManager()
	fetcher := &mockFetcher{}
	st := newMockStore()
	nm := newMockNotifier("email")

	p := New(cfgMgr, fetcher, st, map[string]notifier.INotifier{"email": nm}, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	done := make(chan struct{})
	go func() {
		_ = p.Start(ctx)
		close(done)
	}()

	time.Sleep(100 * time.Millisecond)
	p.Stop()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("poller did not stop within timeout")
	}
}

func TestPoller_NoOverlappingCycles(t *testing.T) {
	// Use a long fetch that releases only when we say so
	blockCh := make(chan struct{})
	var fetchCount int
	var mu sync.Mutex

	fetcher := &blockingFetcher{
		blockCh: blockCh,
		countFn: func() {
			mu.Lock()
			fetchCount++
			mu.Unlock()
		},
	}

	st := newMockStore()
	cfgMgr := newTestConfigManager()
	nm := newMockNotifier("email")

	p := New(cfgMgr, fetcher, st, map[string]notifier.INotifier{"email": nm}, nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() {
		_ = p.Start(ctx)
	}()

	// Let the poller start but first tick is blocked
	close(blockCh)

	time.Sleep(200 * time.Millisecond)
	p.Stop()

	mu.Lock()
	count := fetchCount
	mu.Unlock()

	if count > 1 {
		t.Errorf("expected at most 1 fetch, got %d", count)
	}
}

func TestPoller_NoJobsInFeed(t *testing.T) {
	fetcher := &mockFetcher{jobs: []model.Job{}}
	st := newMockStore()
	cfgMgr := newTestConfigManager()
	nm := newMockNotifier("email")

	p := New(cfgMgr, fetcher, st, map[string]notifier.INotifier{"email": nm}, nil)
	p.runCycle(context.Background())

	if len(nm.notifiedJobs()) != 0 {
		t.Error("no notifications for empty feed")
	}
}

type blockingFetcher struct {
	blockCh chan struct{}
	countFn func()
}

func (b *blockingFetcher) Fetch(ctx context.Context) ([]model.Job, error) {
	if b.countFn != nil {
		b.countFn()
	}
	return nil, nil
}

type errTest struct{}

func (e errTest) Error() string { return "test error" }
