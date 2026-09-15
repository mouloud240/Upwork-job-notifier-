package fetcher

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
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

type mockHTTPClient struct {
	doFn       func(req *http.Request) (*http.Response, error)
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

func TestTokenManager_Expiry(t *testing.T) {
	db := newTestDB(t)
	tm := NewTokenManager(db, "test-id", "test-secret", nil)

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

func TestTokenManager_Refresh(t *testing.T) {
	db := newTestDB(t)
	tm := NewTokenManager(db, "test-id", "test-secret", nil)
	if err := tm.StoreInitialTokens("expired", "my-refresh-token", 0); err != nil {
		t.Fatal(err)
	}

	refreshCount := 0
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
	}
	tm.SetHTTPClient(httpClient)

	at, _, err := tm.EnsureValidToken()
	if err != nil {
		t.Fatalf("EnsureValidToken: %v", err)
	}

	if refreshCount != 1 {
		t.Errorf("expected 1 token refresh, got %d", refreshCount)
	}
	if at != "new-access-token" {
		t.Errorf("expected refreshed token, got %q", at)
	}
}
