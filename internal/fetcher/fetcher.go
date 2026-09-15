package fetcher

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mouloud/upwork-tracker/internal/model"
)

type Fetcher interface {
	Fetch(ctx context.Context) ([]model.Job, error)
}

type HTTPClient interface {
	Do(req *http.Request) (*http.Response, error)
	PostForm(url string, data string) (*http.Response, error)
}

type defaultHTTPClient struct {
	client *http.Client
}

func defaultHTTPClientInstance() *http.Client {
	return &http.Client{Timeout: 30 * time.Second}
}

func (d *defaultHTTPClient) Do(req *http.Request) (*http.Response, error) {
	return d.client.Do(req)
}

func (d *defaultHTTPClient) PostForm(urlStr string, data string) (*http.Response, error) {
	form, _ := url.ParseQuery(data)
	var b strings.Builder
	for k, vs := range form {
		for _, v := range vs {
			b.WriteString(url.QueryEscape(k))
			b.WriteString("=")
			b.WriteString(url.QueryEscape(v))
			b.WriteString("&")
		}
	}
	body := strings.TrimRight(b.String(), "&")

	req, err := http.NewRequest(http.MethodPost, urlStr, io.NopCloser(strings.NewReader(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return d.client.Do(req)
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
}
