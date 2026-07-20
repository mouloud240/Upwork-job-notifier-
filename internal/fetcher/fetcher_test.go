package fetcher

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"

	bolt "go.etcd.io/bbolt"
)

func newTestDB(t *testing.T) *bolt.DB {
	t.Helper()
	path := t.TempDir() + "/test.db"
	db, err := bolt.Open(path, 0600, nil)
	if err != nil {
		t.Fatal(err)
	}
	err = db.Update(func(tx *bolt.Tx) error {
		_, err := tx.CreateBucketIfNotExists([]byte(authBucket))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func newTestTokenManager(t *testing.T, db *bolt.DB) *TokenManager {
	t.Helper()
	tm := NewTokenManager(db, "test-id", "test-secret", "", nil)
	return tm
}

type mockGraphQLServer struct {
	srv     *httptest.Server
	t       *testing.T
	routes  map[string]string
	mu      sync.Mutex
	callLog []string
}

func newMockGraphQLServer(t *testing.T) *mockGraphQLServer {
	t.Helper()
	m := &mockGraphQLServer{
		t:      t,
		routes: make(map[string]string),
	}
	m.srv = httptest.NewServer(http.HandlerFunc(m.handle))
	t.Cleanup(func() { m.srv.Close() })
	return m
}

func (m *mockGraphQLServer) URL() string { return m.srv.URL }

func (m *mockGraphQLServer) handle(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var req graphqlRequest
	json.Unmarshal(body, &req)

	m.mu.Lock()
	m.callLog = append(m.callLog, req.Query)
	m.mu.Unlock()

	fixture := m.matchFixture(req.Query)
	if fixture == "" {
		m.t.Logf("unmatched query: %s", req.Query[:min(200, len(req.Query))])
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"data":{}}`))
		return
	}

	data, err := os.ReadFile(fixture)
	if err != nil {
		m.t.Fatalf("read fixture %s: %v", fixture, err)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(data)
}

func (m *mockGraphQLServer) matchFixture(query string) string {
	if contains(query, "marketplaceJobPostingsSearch") {
		return "testdata/search.json"
	}
	if contains(query, "marketplaceJobPostingsContents") {
		return "testdata/contents.json"
	}
	if contains(query, "marketplaceJobPosting") {
		return "testdata/activity.json"
	}
	return ""
}

func (m *mockGraphQLServer) calls() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string{}, m.callLog...)
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && search(s, substr)
}

func search(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

type mockHTTPClient struct {
	doFn      func(req *http.Request) (*http.Response, error)
	postFormFn func(urlStr, data string) (*http.Response, error)
}

func (m *mockHTTPClient) Do(req *http.Request) (*http.Response, error) {
	return m.doFn(req)
}

func (m *mockHTTPClient) PostForm(urlStr, data string) (*http.Response, error) {
	if m.postFormFn != nil {
		return m.postFormFn(urlStr, data)
	}
	return nil, nil
}

func setupTestFetcher(t *testing.T) (*GraphQLFetcher, *mockGraphQLServer, *bolt.DB) {
	t.Helper()
	db := newTestDB(t)
	tm := newTestTokenManager(t, db)

	mockAPI := newMockGraphQLServer(t)
	httpClient := &mockHTTPClient{
		doFn: func(req *http.Request) (*http.Response, error) {
			return mockAPI.srv.Client().Do(req)
		},
	}

	// Store valid tokens so fetch works without real auth
	if err := tm.StoreInitialTokens("test-access-token", "test-refresh-token", 86400); err != nil {
		t.Fatal(err)
	}
	if err := tm.StoreOrgID("test-org"); err != nil {
		t.Fatal(err)
	}
	tm.SetHTTPClient(httpClient)

	f := NewGraphQLFetcher(tm, "golang", mockAPI.URL(), nil)
	return f, mockAPI, db
}

func TestGraphQLFetch_ReturnsAllJobs(t *testing.T) {
	f, mockAPI, _ := setupTestFetcher(t)

	jobs, err := f.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}

	if len(jobs) != 3 {
		t.Fatalf("expected 3 jobs, got %d", len(jobs))
	}

	j1 := jobs[0]
	if j1.ID != "~01abc123" {
		t.Errorf("job 1 ID: %s", j1.ID)
	}
	if j1.Title != "Looking for Go Developer to build REST API" {
		t.Errorf("job 1 Title: %q", j1.Title)
	}
	if j1.ProposalCount != 5 {
		t.Errorf("job 1 ProposalCount: expected 5, got %d", j1.ProposalCount)
	}
	if j1.Description == "" {
		t.Error("job 1 should have description")
	}
	if j1.URL == "" {
		t.Error("job 1 should have URL")
	}

	calls := mockAPI.calls()
	if len(calls) < 3 {
		t.Errorf("expected at least 3 GraphQL calls (search + contents + activity), got %d", len(calls))
	}
}

func TestGraphQLFetch_EmptySearch(t *testing.T) {
	db := newTestDB(t)
	tm := newTestTokenManager(t, db)
	if err := tm.StoreInitialTokens("token", "rt", 86400); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"data":{"marketplaceJobPostingsSearch":{"totalCount":0,"edges":[],"pageInfo":{"hasNextPage":false}}}}`))
	}))
	defer srv.Close()

	httpClient := &mockHTTPClient{
		doFn: func(req *http.Request) (*http.Response, error) {
			return srv.Client().Do(req)
		},
	}
	tm.SetHTTPClient(httpClient)

	f := NewGraphQLFetcher(tm, "noresults", srv.URL, nil)
	jobs, err := f.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(jobs) != 0 {
		t.Errorf("expected 0 jobs, got %d", len(jobs))
	}
}

func TestGraphQLFetch_TokenRefresh(t *testing.T) {
	db := newTestDB(t)
	tm := newTestTokenManager(t, db)
	if err := tm.StoreInitialTokens("expired", "my-refresh-token", 0); err != nil {
		t.Fatal(err)
	}

	refreshCount := 0
	var lastGraphQLToken string

	httpClient := &mockHTTPClient{
		postFormFn: func(urlStr, data string) (*http.Response, error) {
			refreshCount++
			r := httptest.NewRecorder()
			json.NewEncoder(r).Encode(tokenResponse{
				AccessToken:  "new-access-token",
				RefreshToken: "new-refresh-token",
				TokenType:    "Bearer",
				ExpiresIn:    86400,
			})
			return r.Result(), nil
		},
		doFn: func(req *http.Request) (*http.Response, error) {
			lastGraphQLToken = req.Header.Get("Authorization")
			w := httptest.NewRecorder()
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"data":{"marketplaceJobPostingsSearch":{"totalCount":0,"edges":[],"pageInfo":{"hasNextPage":false}}}}`))
			return w.Result(), nil
		},
	}
	tm.SetHTTPClient(httpClient)

	f := NewGraphQLFetcher(tm, "test", "http://graphql.test", nil)
	_, err := f.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}

	if refreshCount != 1 {
		t.Errorf("expected 1 token refresh, got %d", refreshCount)
	}
	if lastGraphQLToken != "Bearer new-access-token" {
		t.Errorf("expected refreshed token in graphql request, got %q", lastGraphQLToken)
	}
}

func TestTokenManager_Expiry(t *testing.T) {
	db := newTestDB(t)
	tm := newTestTokenManager(t, db)

	if err := tm.StoreInitialTokens("at", "rt", 0); err != nil {
		t.Fatal(err)
	}

	if !tm.isExpired() {
		t.Error("should be expired with expires_in=0")
	}

	if err := tm.StoreInitialTokens("at2", "rt2", 86400); err != nil {
		t.Fatal(err)
	}

	if tm.isExpired() {
		t.Error("should not be expired with expires_in=86400")
	}
}

func TestJobURL(t *testing.T) {
	if u := buildJobURL("~01abc123"); u != "https://www.upwork.com/jobs/01abc123" {
		t.Errorf("unexpected job URL: %s", u)
	}
	if u := buildJobURL("01abc123"); u != "https://www.upwork.com/jobs/01abc123" {
		t.Errorf("unexpected job URL: %s", u)
	}
}
