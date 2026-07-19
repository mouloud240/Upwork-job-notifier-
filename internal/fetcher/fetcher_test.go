package fetcher

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func TestFetch_ParsesJobs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "testdata/feed.xml")
	}))
	defer srv.Close()

	f := NewRSSFetcherWithClient(srv.URL, srv.Client())
	jobs, err := f.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}

	if len(jobs) != 3 {
		t.Fatalf("expected 3 jobs, got %d", len(jobs))
	}

	j1 := jobs[0]
	if j1.ID != "~01abc123" {
		t.Errorf("job 1 ID: expected ~01abc123, got %s", j1.ID)
	}
	if j1.Title != "Looking for Go Developer to build REST API" {
		t.Errorf("job 1 Title: got %q", j1.Title)
	}
	if j1.URL != "https://www.upwork.com/jobs/~01abc123" {
		t.Errorf("job 1 URL: got %q", j1.URL)
	}
	if j1.ProposalCount != 5 {
		t.Errorf("job 1 ProposalCount: expected 5, got %d", j1.ProposalCount)
	}

	expectedTime, _ := time.Parse(time.RFC1123Z, "Mon, 15 Jul 2026 10:30:00 +0000")
	if !j1.PostedAt.Equal(expectedTime) {
		t.Errorf("job 1 PostedAt: expected %v, got %v", expectedTime, j1.PostedAt)
	}

	j3 := jobs[2]
	if j3.ID != "~03ghi789" {
		t.Errorf("job 3 ID: got %q", j3.ID)
	}
	if j3.ProposalCount != -1 {
		t.Errorf("job 3 ProposalCount: expected -1 (missing), got %d", j3.ProposalCount)
	}
}

func TestFetch_NetworkError(t *testing.T) {
	f := NewRSSFetcher("http://127.0.0.1:1/nonexistent")
	_, err := f.Fetch(context.Background())
	if err == nil {
		t.Fatal("expected error on network failure")
	}
}

func TestFetch_Non200Status(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	f := NewRSSFetcherWithClient(srv.URL, srv.Client())
	_, err := f.Fetch(context.Background())
	if err == nil {
		t.Fatal("expected error on non-200 status")
	}
}

func TestFetch_MalformedXML(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("not xml"))
	}))
	defer srv.Close()

	f := NewRSSFetcherWithClient(srv.URL, srv.Client())
	_, err := f.Fetch(context.Background())
	if err == nil {
		t.Fatal("expected error on malformed XML")
	}
}

func TestFetch_ContextCanceled(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "testdata/feed.xml")
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	f := NewRSSFetcherWithClient(srv.URL, srv.Client())
	_, err := f.Fetch(ctx)
	if err == nil {
		t.Fatal("expected error on canceled context")
	}
}

func TestParseRSS_ValidFixture(t *testing.T) {
	data, err := os.ReadFile("testdata/feed.xml")
	if err != nil {
		t.Fatal(err)
	}

	jobs, err := parseRSS(data)
	if err != nil {
		t.Fatalf("parseRSS: %v", err)
	}

	if len(jobs) != 3 {
		t.Fatalf("expected 3 jobs, got %d", len(jobs))
	}
}

func TestParseRSS_InvalidXML(t *testing.T) {
	_, err := parseRSS([]byte("<not>xml"))
	if err == nil {
		t.Fatal("expected error for invalid XML")
	}
}

func TestParseRSS_EmptyFeed(t *testing.T) {
	empty := `<?xml version="1.0"?><rss version="2.0"><channel></channel></rss>`
	jobs, err := parseRSS([]byte(empty))
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 0 {
		t.Errorf("expected 0 jobs, got %d", len(jobs))
	}
}
