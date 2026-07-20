package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/mouloud/upwork-tracker/internal/config"

	bolt "go.etcd.io/bbolt"
)

func runAuth() {
	if len(os.Args) < 4 {
		fmt.Fprintf(os.Stderr, "Usage: %s auth <config.yaml>\n", os.Args[0])
		os.Exit(1)
	}

	configPath := os.Args[3]
	cfg, err := config.ParseFile(configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to load config: %v\n", err)
		os.Exit(1)
	}

	if cfg.Upwork.ClientID == "" {
		fmt.Fprintf(os.Stderr, "upwork.client_id is required in config\n")
		os.Exit(1)
	}

	verifier := generateCodeVerifier()
	challenge := generateCodeChallenge(verifier)

	redirectURI := "http://localhost:8899/callback"

	authURL := fmt.Sprintf(
		"https://www.upwork.com/ab/account-security/oauth2/authorize?response_type=code&client_id=%s&redirect_uri=%s&code_challenge=%s&code_challenge_method=S256",
		cfg.Upwork.ClientID, redirectURI, challenge,
	)

	fmt.Println("Open this URL in your browser:")
	fmt.Printf("\n  %s\n\n", authURL)

	codeCh := make(chan string, 1)
	errCh := make(chan error, 1)

	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		code := r.URL.Query().Get("code")
		errorParam := r.URL.Query().Get("error")
		if errorParam != "" {
			w.Write([]byte("Authorization failed: " + errorParam))
			errCh <- fmt.Errorf("authorization error: %s", errorParam)
			return
		}
		if code == "" {
			w.Write([]byte("Missing authorization code"))
			errCh <- fmt.Errorf("no code in callback")
			return
		}
		w.Write([]byte("Authorization successful! You can close this window."))
		codeCh <- code
	})

	l, err := net.Listen("tcp", ":8899")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to bind port 8899: %v\n", err)
		os.Exit(1)
	}

	srv := &http.Server{Handler: mux}
	go srv.Serve(l)

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	fmt.Println("Waiting for authorization...")

	var code string
	select {
	case code = <-codeCh:
	case err := <-errCh:
		srv.Shutdown(context.Background())
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	case <-sigCh:
		srv.Shutdown(context.Background())
		fmt.Println("\nAborted.")
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	srv.Shutdown(ctx)

	fmt.Println("Exchanging code for tokens...")

	tokenPayload := fmt.Sprintf(
		"grant_type=authorization_code&client_id=%s&client_secret=%s&code=%s&redirect_uri=%s&code_verifier=%s",
		cfg.Upwork.ClientID, cfg.Upwork.ClientSecret, code, redirectURI, verifier,
	)

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Post(
		"https://www.upwork.com/api/v3/oauth2/token",
		"application/x-www-form-urlencoded",
		strings.NewReader(tokenPayload),
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Token exchange failed: %v\n", err)
		os.Exit(1)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)

	var tr tokenResponseAuth
	if err := json.Unmarshal(body, &tr); err != nil {
		fmt.Fprintf(os.Stderr, "Failed to parse token response: %v\n%s\n", err, string(body))
		os.Exit(1)
	}

	if tr.AccessToken == "" {
		fmt.Fprintf(os.Stderr, "Token exchange failed (status %d): %s\n", resp.StatusCode, string(body))
		os.Exit(1)
	}

	fmt.Printf("\nRefresh token obtained: %s\n\n", tr.RefreshToken)

	dbPath := findDBPath()
	if dbPath == "" {
		fmt.Println("Add this to your config.yaml:")
		fmt.Printf("  refresh_token: \"%s\"\n\n", tr.RefreshToken)
		return
	}

	db, err := bolt.Open(dbPath, 0600, nil)
	if err != nil {
		fmt.Println("Could not open DB to store tokens — add this to your config.yaml:")
		fmt.Printf("  refresh_token: \"%s\"\n\n", tr.RefreshToken)
		return
	}
	defer db.Close()

	if err := db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists([]byte("auth"))
		if err != nil {
			return err
		}
		b.Put([]byte("access_token"), []byte(tr.AccessToken))
		b.Put([]byte("refresh_token"), []byte(tr.RefreshToken))
		expBytes, _ := json.Marshal(time.Now().Add(time.Duration(tr.ExpiresIn) * time.Second))
		b.Put([]byte("expires_at"), expBytes)
		return nil
	}); err != nil {
		fmt.Fprintf(os.Stderr, "Failed to store tokens: %v\n", err)
		os.Exit(1)
	}

	fmt.Println("Tokens stored in database.")

	fetchAndStoreOrgID(db, tr.AccessToken, cfg.Upwork.GraphQLURL)

	fmt.Println("\nUpdate your config.yaml with:")
	fmt.Printf("  refresh_token: \"%s\"\n", tr.RefreshToken)
}

func fetchAndStoreOrgID(db *bolt.DB, accessToken, graphqlURL string) {
	query := `{"query":"{ companySelector { items { title organizationId } } }"}`
	req, _ := http.NewRequest(http.MethodPost, graphqlURL, strings.NewReader(query))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessToken)

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var result struct {
		Data struct {
			CompanySelector struct {
				Items []struct {
					Title          string `json:"title"`
					OrganizationID string `json:"organizationId"`
				} `json:"items"`
			} `json:"companySelector"`
		} `json:"data"`
	}
	json.Unmarshal(body, &result)

	if len(result.Data.CompanySelector.Items) > 0 {
		orgID := result.Data.CompanySelector.Items[0].OrganizationID
		db.Update(func(tx *bolt.Tx) error {
			b := tx.Bucket([]byte("auth"))
			if b == nil {
				return nil
			}
			b.Put([]byte("org_id"), []byte(orgID))
			return nil
		})
		fmt.Printf("Organization ID stored: %s (%s)\n", orgID, result.Data.CompanySelector.Items[0].Title)
	}
}

func findDBPath() string {
	paths := []string{
		os.Getenv("DB_PATH"),
		"data/upwork-tracker.db",
	}
	for _, p := range paths {
		if p == "" {
			continue
		}
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func generateCodeVerifier() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64URLEncode(b)
}

func generateCodeChallenge(verifier string) string {
	h := sha256.Sum256([]byte(verifier))
	return base64URLEncode(h[:])
}

func base64URLEncode(data []byte) string {
	return strings.TrimRight(base64.URLEncoding.EncodeToString(data), "=")
}

func init() {
	if len(os.Args) > 1 && os.Args[1] == "auth" {
		runAuth()
	}
}

type tokenResponseAuth struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
}
