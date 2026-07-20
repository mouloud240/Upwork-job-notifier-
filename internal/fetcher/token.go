package fetcher

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"
)

var ErrTokenNotFound = errors.New("token not found")

const authBucket = "auth"

const (
	keyAccessToken  = "access_token"
	keyRefreshToken = "refresh_token"
	keyExpiresAt    = "expires_at"
	keyOrgID        = "org_id"
)

type TokenManager struct {
	db          *bolt.DB
	clientID    string
	clientSec   string
	graphqlURL  string
	client      HTTPClient
	logger      *slog.Logger
	mu          sync.Mutex
}

func NewTokenManager(db *bolt.DB, clientID, clientSecret, graphqlURL string, logger *slog.Logger) *TokenManager {
	if logger == nil {
		logger = slog.Default()
	}
	return &TokenManager{
		db:         db,
		clientID:   clientID,
		clientSec:  clientSecret,
		graphqlURL: graphqlURL,
		client:     &defaultHTTPClient{client: defaultHTTPClientInstance()},
		logger:     logger,
	}
}

func (tm *TokenManager) SetHTTPClient(c HTTPClient) {
	tm.client = c
}

func (tm *TokenManager) EnsureValidToken() (string, string, error) {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	at, err := tm.getAccessToken()
	if err == nil && !tm.isExpired() {
		orgID, _ := tm.getOrgID()
		return at, orgID, nil
	}

	return tm.refreshToken()
}

func (tm *TokenManager) isExpired() bool {
	expiresStr, err := tm.getToken(keyExpiresAt)
	if err != nil {
		return true
	}
	var expiresAt time.Time
	if err := json.Unmarshal([]byte(expiresStr), &expiresAt); err != nil {
		return true
	}
	return time.Now().After(expiresAt.Add(-5 * time.Minute))
}

func (tm *TokenManager) refreshToken() (string, string, error) {
	rt, err := tm.getToken(keyRefreshToken)
	if err != nil {
		return "", "", fmt.Errorf("no refresh token available: %w", ErrTokenNotFound)
	}

	tm.logger.Debug("refreshing access token")

	payload := fmt.Sprintf(
		"grant_type=refresh_token&client_id=%s&client_secret=%s&refresh_token=%s",
		tm.clientID, tm.clientSec, rt,
	)

	resp, err := tm.client.PostForm("https://www.upwork.com/api/v3/oauth2/token", payload)
	if err != nil {
		return "", "", fmt.Errorf("refresh token request: %w", err)
	}
	defer resp.Body.Close()

	var tr tokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&tr); err != nil {
		return "", "", fmt.Errorf("decode token response: %w", err)
	}

	if tr.AccessToken == "" {
		return "", "", fmt.Errorf("refresh token response missing access_token (status %d)", resp.StatusCode)
	}

	if err := tm.setToken(keyAccessToken, tr.AccessToken); err != nil {
		return "", "", fmt.Errorf("store access_token: %w", err)
	}

	if tr.RefreshToken != "" {
		if err := tm.setToken(keyRefreshToken, tr.RefreshToken); err != nil {
			return "", "", fmt.Errorf("store refresh_token: %w", err)
		}
	}

	expiresAt := time.Now().Add(time.Duration(tr.ExpiresIn) * time.Second)
	expBytes, _ := json.Marshal(expiresAt)
	if err := tm.setTokenRaw(keyExpiresAt, string(expBytes)); err != nil {
		return "", "", fmt.Errorf("store expires_at: %w", err)
	}

	tm.logger.Info("access token refreshed", "expires", expiresAt.Format(time.RFC3339))

	orgID, _ := tm.getOrgID()
	return tr.AccessToken, orgID, nil
}

func (tm *TokenManager) SeedRefreshToken(token string) error {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	existing, err := tm.getToken(keyRefreshToken)
	if err == nil && existing != "" {
		return nil
	}
	return tm.setToken(keyRefreshToken, token)
}

func (tm *TokenManager) StoreInitialTokens(accessToken, refreshToken string, expiresIn int) error {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	if err := tm.setToken(keyAccessToken, accessToken); err != nil {
		return err
	}
	if err := tm.setToken(keyRefreshToken, refreshToken); err != nil {
		return err
	}

	expiresAt := time.Now().Add(time.Duration(expiresIn) * time.Second)
	expBytes, _ := json.Marshal(expiresAt)
	return tm.setTokenRaw(keyExpiresAt, string(expBytes))
}

func (tm *TokenManager) StoreOrgID(orgID string) error {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	return tm.setToken(keyOrgID, orgID)
}

func (tm *TokenManager) getAccessToken() (string, error) {
	return tm.getToken(keyAccessToken)
}

func (tm *TokenManager) getOrgID() (string, error) {
	return tm.getToken(keyOrgID)
}

func (tm *TokenManager) getToken(key string) (string, error) {
	var val string
	err := tm.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(authBucket))
		if b == nil {
			return ErrTokenNotFound
		}
		v := b.Get([]byte(key))
		if v == nil {
			return ErrTokenNotFound
		}
		val = string(v)
		return nil
	})
	return val, err
}

func (tm *TokenManager) setToken(key, value string) error {
	return tm.setTokenRaw(key, value)
}

func (tm *TokenManager) setTokenRaw(key, value string) error {
	return tm.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(authBucket))
		if b == nil {
			return fmt.Errorf("bucket %s not found", authBucket)
		}
		return b.Put([]byte(key), []byte(value))
	})
}
