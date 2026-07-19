package notifier

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mouloud/upwork-tracker/internal/config"
	"github.com/mouloud/upwork-tracker/internal/model"
)

func makeTelegramNotifier(t *testing.T, srv *httptest.Server, cfg *config.TelegramConfig) *TelegramNotifier {
	t.Helper()
	return NewTelegramNotifierWithClientAndBase(cfg, srv.Client(), srv.URL, nil)
}

func TestTelegramNotifier_SendSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		if r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("expected JSON content type, got %s", r.Header.Get("Content-Type"))
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"ok":true,"result":{"message_id":123}}`))
	}))
	defer srv.Close()

	cfg := &config.TelegramConfig{
		BotToken: "test-token",
		ChatID:   "12345",
	}

	n := makeTelegramNotifier(t, srv, cfg)
	job := model.Job{
		Title:           "Go Developer",
		URL:             "https://upwork.com/jobs/123",
		Description:     "Build REST API with Go",
		PostedAt:        time.Now(),
		ProposalCount:   3,
		MatchedKeywords: []string{"go"},
	}

	err := n.Notify(context.Background(), job)
	if err != nil {
		t.Fatalf("Notify: %v", err)
	}
}

func TestTelegramNotifier_RetryOn5xx(t *testing.T) {
	count := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count++
		if count < 3 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	cfg := &config.TelegramConfig{
		BotToken: "test-token",
		ChatID:   "12345",
	}

	n := makeTelegramNotifier(t, srv, cfg)
	job := model.Job{Title: "Test", URL: "https://example.com"}

	err := n.Notify(context.Background(), job)
	if err != nil {
		t.Fatalf("Notify should succeed after retry: %v", err)
	}
	if count < 3 {
		t.Errorf("expected at least 3 attempts, got %d", count)
	}
}

func TestTelegramNotifier_NoRetryOn4xx(t *testing.T) {
	count := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count++
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()

	cfg := &config.TelegramConfig{
		BotToken: "test-token",
		ChatID:   "12345",
	}

	n := makeTelegramNotifier(t, srv, cfg)
	job := model.Job{Title: "Test", URL: "https://example.com"}

	err := n.Notify(context.Background(), job)
	if err != nil {
		t.Fatalf("Notify should not return error on 4xx: %v", err)
	}
	if count != 1 {
		t.Errorf("expected 1 attempt (no retry on 4xx), got %d", count)
	}
}

func TestTelegramNotifier_ContextCanceled(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	cfg := &config.TelegramConfig{
		BotToken: "test-token",
		ChatID:   "12345",
	}

	n := makeTelegramNotifier(t, srv, cfg)
	job := model.Job{Title: "Test", URL: "https://example.com"}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := n.Notify(ctx, job)
	if err != nil {
		t.Fatalf("Notify should return nil on canceled context: %v", err)
	}
}

func TestTelegramNotifier_Name(t *testing.T) {
	n := NewTelegramNotifier(&config.TelegramConfig{}, nil)
	if n.Name() != "telegram" {
		t.Errorf("expected 'telegram', got %q", n.Name())
	}
}

func TestTelegramNotifier_BuildMessage(t *testing.T) {
	n := NewTelegramNotifier(&config.TelegramConfig{}, nil)
	posted := time.Date(2026, 7, 15, 10, 30, 0, 0, time.UTC)

	job := model.Job{
		Title:           "Go Developer",
		URL:             "https://upwork.com/jobs/123",
		Description:     "Build REST API with Go and PostgreSQL",
		PostedAt:        posted,
		ProposalCount:   5,
		MatchedKeywords: []string{"go", "golang"},
	}

	msg := n.buildMessage(job)

	if !strings.Contains(msg, "Go Developer") {
		t.Error("message missing title")
	}
	if !strings.Contains(msg, "upwork.com/jobs/123") {
		t.Error("message missing URL")
	}
	if !strings.Contains(msg, "Proposals: 5") {
		t.Error("message missing proposals")
	}
	if !strings.Contains(msg, "Keywords:") {
		t.Error("message missing keywords")
	}
	if !strings.Contains(msg, "Build REST API") {
		t.Error("message missing description")
	}
}

func TestTelegramNotifier_BuildMessage_LongDescription(t *testing.T) {
	n := NewTelegramNotifier(&config.TelegramConfig{}, nil)

	longDesc := strings.Repeat("z", 500)
	job := model.Job{
		Title:       "Test",
		URL:         "https://example.com",
		Description: longDesc,
		PostedAt:    time.Now(),
	}

	msg := n.buildMessage(job)
	// Long description should be truncated — the original full string should not appear
	if strings.Contains(msg, strings.Repeat("z", 500)) {
		t.Error("long description should be truncated")
	}
	// Message should still exist and not be empty
	if len(msg) == 0 {
		t.Error("message should not be empty")
	}
}
