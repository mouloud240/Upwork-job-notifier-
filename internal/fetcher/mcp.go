package fetcher

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/mouloud/upwork-tracker/internal/model"
)

// ErrMCPUnauthorized signals the MCP server rejected our token.
// Re-run `upwork-tracker auth` (same Upwork OAuth app) and retry.
var ErrMCPUnauthorized = errors.New("mcp unauthorized: re-run `upwork-tracker auth`")

const mcpProtocolVersion = "2025-03-26"

// MCPFetcher implements Fetcher by calling the Upwork MCP server
// (Streamable HTTP transport, JSON-RPC) instead of raw GraphQL.
// One search call per page replaces the old search+contents+activity round trips.
type MCPFetcher struct {
	tokenMgr    *TokenManager
	searchQuery string
	serverURL   string
	logger      *slog.Logger
	http        *http.Client
	maxPages    int

	mu        sync.Mutex
	sessionID string
	tools     map[string]string // hint -> resolved tool name
	orgUID    string
}

func NewMCPFetcher(tokenMgr *TokenManager, searchQuery, serverURL string, logger *slog.Logger) *MCPFetcher {
	if logger == nil {
		logger = slog.Default()
	}
	return &MCPFetcher{
		tokenMgr:    tokenMgr,
		searchQuery: searchQuery,
		serverURL:   serverURL,
		logger:      logger,
		http:        &http.Client{Timeout: 30 * time.Second},
		maxPages:    5,
	}
}

func (f *MCPFetcher) Fetch(ctx context.Context) ([]model.Job, error) {
	accessToken, _, err := f.tokenMgr.EnsureValidToken()
	if err != nil {
		return nil, fmt.Errorf("ensure token: %w", err)
	}

	if err := f.ensureReady(ctx, accessToken); err != nil {
		return nil, err
	}

	var jobs []model.Job
	cursor := ""
	for page := 0; page < f.maxPages; page++ {
		f.logger.Debug("mcp search page", "page", page+1, "cursor", cursor)

		params := map[string]any{
			"query":                f.searchQuery,
			"sort":                 "recency",
			"limit":                10,
			"include_full_details": true,
		}
		if cursor != "" {
			params["cursor"] = cursor
		}
		res, err := f.callTool(ctx, accessToken, "find_jobs", map[string]any{
			"action":  "search",
			"org_uid": f.orgUID,
			"params":  params,
		})
		if err != nil {
			return nil, fmt.Errorf("mcp search: %w", err)
		}

		var pageResult struct {
			Jobs     []mcpJob `json:"jobs"`
			PageInfo struct {
				HasNextPage bool   `json:"hasNextPage"`
				EndCursor   string `json:"endCursor"`
			} `json:"pageInfo"`
		}
		if err := json.Unmarshal(res, &pageResult); err != nil {
			return nil, fmt.Errorf("decode mcp search result: %w", err)
		}

		for _, j := range pageResult.Jobs {
			jobs = append(jobs, j.toJob())
		}

		if !pageResult.PageInfo.HasNextPage {
			break
		}
		cursor = pageResult.PageInfo.EndCursor
	}

	f.logger.Debug("mcp search complete", "total", len(jobs))
	return jobs, nil
}

// ensureReady performs the MCP handshake once: initialize, tools/list,
// then resolves the org UID via the accounts tool.
func (f *MCPFetcher) ensureReady(ctx context.Context, token string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.orgUID != "" {
		return nil
	}

	if _, err := f.rpcLocked(ctx, token, "initialize", map[string]any{
		"protocolVersion": mcpProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "upwork-tracker", "version": "1.0.0"},
	}); err != nil {
		return fmt.Errorf("mcp initialize: %w", err)
	}
	// Notification; no response body expected.
	_, _ = f.rpcLocked(ctx, token, "notifications/initialized", nil)

	raw, err := f.rpcLocked(ctx, token, "tools/list", map[string]any{})
	if err != nil {
		return fmt.Errorf("mcp tools/list: %w", err)
	}
	var listed struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &listed); err != nil {
		return fmt.Errorf("decode mcp tools: %w", err)
	}
	f.tools = map[string]string{}
	for _, t := range listed.Tools {
		for _, hint := range []string{"find_jobs", "list_accounts"} {
			if _, ok := f.tools[hint]; !ok && strings.Contains(t.Name, hint) {
				f.tools[hint] = t.Name
			}
		}
	}
	if f.tools["find_jobs"] == "" {
		return fmt.Errorf("mcp server has no job search tool (tools: %d listed)", len(listed.Tools))
	}

	uid, err := f.discoverOrgUID(ctx, token)
	if err != nil {
		return err
	}
	f.orgUID = uid
	return nil
}

func (f *MCPFetcher) discoverOrgUID(ctx context.Context, token string) (string, error) {
	name, ok := f.tools["list_accounts"]
	if !ok {
		return "", fmt.Errorf("mcp server has no accounts tool")
	}
	raw, err := f.callToolLocked(ctx, token, name, map[string]any{})
	if err != nil {
		return "", fmt.Errorf("mcp accounts: %w", err)
	}
	var accounts struct {
		Accounts []struct {
			OrgUID string `json:"org_uid"`
			Role   string `json:"role"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal(raw, &accounts); err != nil {
		return "", fmt.Errorf("decode mcp accounts: %w", err)
	}
	if len(accounts.Accounts) == 0 {
		return "", fmt.Errorf("mcp accounts: no accounts returned")
	}
	for _, a := range accounts.Accounts {
		if a.Role == "TALENT" {
			return a.OrgUID, nil
		}
	}
	return accounts.Accounts[0].OrgUID, nil
}

func (f *MCPFetcher) callTool(ctx context.Context, token, hint string, args map[string]any) (json.RawMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name, ok := f.tools[hint]
	if !ok {
		name = hint // tools/list failed earlier; try literal name
	}
	return f.callToolLocked(ctx, token, name, args)
}

func (f *MCPFetcher) callToolLocked(ctx context.Context, token, name string, args map[string]any) (json.RawMessage, error) {
	raw, err := f.rpcLocked(ctx, token, "tools/call", map[string]any{
		"name":      name,
		"arguments": args,
	})
	if err != nil {
		return nil, err
	}
	var res struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("decode tool result envelope: %w", err)
	}
	for _, c := range res.Content {
		if c.Text != "" {
			return json.RawMessage(c.Text), nil
		}
	}
	return nil, fmt.Errorf("tool %q returned no text content", name)
}

// rpcLocked sends one JSON-RPC message over Streamable HTTP and returns
// the result payload. Handles both plain-JSON and SSE (text/event-stream)
// response bodies.
func (f *MCPFetcher) rpcLocked(ctx context.Context, token, method string, params map[string]any) (json.RawMessage, error) {
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  method,
		"params":  params,
	})
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.serverURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+token)
	if f.sessionID != "" {
		req.Header.Set("Mcp-Session-Id", f.sessionID)
	}

	resp, err := f.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("mcp %s: %w", method, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		return nil, ErrMCPUnauthorized
	}
	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		f.sessionID = sid
	}

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read mcp response: %w", err)
	}
	if resp.StatusCode == http.StatusAccepted || len(bytes.TrimSpace(respBody)) == 0 {
		return nil, nil // notification accepted, no content
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("mcp %s failed (status %d): %s", method, resp.StatusCode, string(respBody))
	}

	payload := respBody
	if strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
		payload, err = lastSSEData(respBody)
		if err != nil {
			return nil, fmt.Errorf("mcp %s sse: %w", method, err)
		}
	}

	var msg struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(payload, &msg); err != nil {
		return nil, fmt.Errorf("decode mcp response: %w", err)
	}
	if msg.Error != nil {
		return nil, fmt.Errorf("mcp %s: %s", method, msg.Error.Message)
	}
	return msg.Result, nil
}

// lastSSEData extracts the last `data:` payload from an SSE stream.
func lastSSEData(body []byte) ([]byte, error) {
	var last []byte
	for _, line := range strings.Split(string(body), "\n") {
		if d, ok := strings.CutPrefix(strings.TrimSpace(line), "data:"); ok {
			if b := bytes.TrimSpace([]byte(d)); len(b) > 0 {
				last = b
			}
		}
	}
	if last == nil {
		return nil, fmt.Errorf("no data in sse stream")
	}
	return last, nil
}

type mcpJob struct {
	ID               string `json:"id"`
	Title            string `json:"title"`
	Description      string `json:"description"`
	DescriptionFull  string `json:"description_full"`
	Snippet          string `json:"description_snippet"`
	URL              string `json:"url"`
	PublishedDate    string `json:"published_date"`
	CreatedDate      string `json:"created_date"`
	ProposalCountRaw *int   `json:"proposal_count"`
}

func (j mcpJob) toJob() model.Job {
	desc := j.Description
	if desc == "" {
		desc = j.DescriptionFull
	}
	if desc == "" {
		desc = j.Snippet
	}
	// ponytail: strip MCP untrusted-content wrapper, plain text compare downstream
	desc = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(desc,
		"<untrusted_participant_content>", ""), "</untrusted_participant_content>", ""))

	posted := j.PublishedDate
	if posted == "" {
		posted = j.CreatedDate
	}
	postedAt, _ := time.Parse(time.RFC3339, posted)

	proposals := -1
	if j.ProposalCountRaw != nil {
		proposals = *j.ProposalCountRaw
	}

	url := j.URL
	if i := strings.Index(url, "?"); i >= 0 {
		url = url[:i] // strip utm_* tracking params
	}

	return model.Job{
		ID:            j.ID,
		Title:         j.Title,
		Description:   desc,
		URL:           url,
		PostedAt:      postedAt,
		ProposalCount: proposals,
	}
}
