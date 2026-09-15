package fetcher

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
)

type mockMCPServer struct {
	srv     *httptest.Server
	t       *testing.T
	mu      sync.Mutex
	methods []string
	sse     bool
	status  int // if != 0, tools/call find_jobs returns this status
}

func newMockMCPServer(t *testing.T) *mockMCPServer {
	t.Helper()
	m := &mockMCPServer{t: t}
	m.srv = httptest.NewServer(http.HandlerFunc(m.handle))
	t.Cleanup(func() { m.srv.Close() })
	return m
}

func (m *mockMCPServer) handle(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var msg struct {
		Method string `json:"method"`
		Params struct {
			Name      string `json:"name"`
			Arguments struct {
				Params map[string]any `json:"params"`
			} `json:"arguments"`
		} `json:"params"`
	}
	_ = json.Unmarshal(body, &msg)

	m.mu.Lock()
	m.methods = append(m.methods, msg.Method+":"+msg.Params.Name)
	m.mu.Unlock()

	writeRPC := func(result any) {
		payload, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": 1, "result": result,
		})
		if m.sse {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "event: message\ndata: %s\n\n", string(payload))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(payload)
	}

	switch msg.Method {
	case "initialize":
		w.Header().Set("Mcp-Session-Id", "test-session")
		writeRPC(map[string]any{"protocolVersion": "2025-03-26"})
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
	case "tools/list":
		writeRPC(map[string]any{"tools": []any{
			map[string]any{"name": "find_jobs"},
			map[string]any{"name": "list_accounts"},
		}})
	case "tools/call":
		fixture := "testdata/mcp_search.json"
		if msg.Params.Name == "list_accounts" {
			fixture = "testdata/mcp_accounts.json"
		}
		if msg.Params.Name == "find_jobs" && m.status != 0 {
			w.WriteHeader(m.status)
			return
		}
		data, err := os.ReadFile(fixture)
		if err != nil {
			m.t.Fatalf("read fixture %s: %v", fixture, err)
		}
		writeRPC(map[string]any{"content": []any{
			map[string]any{"type": "text", "text": string(data)},
		}})
	default:
		w.WriteHeader(http.StatusBadRequest)
	}
}

func setupTestMCPFetcher(t *testing.T, m *mockMCPServer) *MCPFetcher {
	t.Helper()
	db := newTestDB(t)
	tm := NewTokenManager(db, "test-id", "test-secret", nil)
	if err := tm.StoreInitialTokens("test-access-token", "test-refresh-token", 86400); err != nil {
		t.Fatal(err)
	}
	f := NewMCPFetcher(tm, "golang", m.srv.URL, nil)
	f.http = m.srv.Client()
	return f
}

func TestMCPFetch_ReturnsJobs(t *testing.T) {
	m := newMockMCPServer(t)
	f := setupTestMCPFetcher(t, m)

	jobs, err := f.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(jobs) != 2 {
		t.Fatalf("expected 2 jobs, got %d", len(jobs))
	}

	j1 := jobs[0]
	if j1.ID != "2099879970472523167" {
		t.Errorf("job ID: %s", j1.ID)
	}
	if !strings.Contains(j1.Title, "Golang") {
		t.Errorf("job Title: %q", j1.Title)
	}
	if j1.ProposalCount != 19 {
		t.Errorf("ProposalCount: expected 19, got %d", j1.ProposalCount)
	}
	if strings.Contains(j1.Description, "untrusted_participant_content") {
		t.Errorf("wrapper not stripped: %q", j1.Description)
	}
	if strings.Contains(j1.URL, "utm_") {
		t.Errorf("tracking params not stripped: %q", j1.URL)
	}
	if want := "https://www.upwork.com/jobs/~022099879970472523167"; j1.URL != want {
		t.Errorf("URL: got %q want %q", j1.URL, want)
	}
	if j1.PostedAt.Year() != 2026 {
		t.Errorf("PostedAt not parsed: %v", j1.PostedAt)
	}

	// Second job has no proposal_count -> unknown (-1), snippet-only description.
	j2 := jobs[1]
	if j2.ProposalCount != -1 {
		t.Errorf("missing proposal count should be -1, got %d", j2.ProposalCount)
	}
	if j2.Description == "" {
		t.Error("snippet fallback description should not be empty")
	}
}

func TestMCPFetch_SSETransport(t *testing.T) {
	m := newMockMCPServer(t)
	m.sse = true
	f := setupTestMCPFetcher(t, m)

	jobs, err := f.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch over SSE: %v", err)
	}
	if len(jobs) != 2 {
		t.Fatalf("expected 2 jobs over SSE, got %d", len(jobs))
	}
}

func TestMCPFetch_Unauthorized(t *testing.T) {
	m := newMockMCPServer(t)
	m.status = http.StatusUnauthorized
	f := setupTestMCPFetcher(t, m)

	_, err := f.Fetch(context.Background())
	if err == nil {
		t.Fatal("expected error on 401")
	}
	if !strings.Contains(err.Error(), "auth") {
		t.Errorf("expected re-auth hint, got: %v", err)
	}
}

func TestMCPFetch_NoToken(t *testing.T) {
	db := newTestDB(t)
	tm := NewTokenManager(db, "test-id", "test-secret", nil)
	f := NewMCPFetcher(tm, "golang", "http://localhost:1", nil)

	_, err := f.Fetch(context.Background())
	if err == nil {
		t.Fatal("expected error with no token stored")
	}
}
