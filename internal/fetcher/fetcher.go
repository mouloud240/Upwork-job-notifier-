package fetcher

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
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

type GraphQLFetcher struct {
	tokenMgr    *TokenManager
	searchQuery string
	graphqlURL  string
	logger      *slog.Logger
	maxPages    int
}

func NewGraphQLFetcher(tokenMgr *TokenManager, searchQuery, graphqlURL string, logger *slog.Logger) *GraphQLFetcher {
	if logger == nil {
		logger = slog.Default()
	}
	return &GraphQLFetcher{
		tokenMgr:    tokenMgr,
		searchQuery: searchQuery,
		graphqlURL:  graphqlURL,
		logger:      logger,
		maxPages:    5,
	}
}

func (f *GraphQLFetcher) Fetch(ctx context.Context) ([]model.Job, error) {
	accessToken, orgID, err := f.tokenMgr.EnsureValidToken()
	if err != nil {
		return nil, fmt.Errorf("ensure token: %w", err)
	}

	jobIDs, err := f.searchAll(ctx, accessToken, orgID)
	if err != nil {
		return nil, fmt.Errorf("search jobs: %w", err)
	}

	if len(jobIDs) == 0 {
		return nil, nil
	}

	contents, err := f.fetchContents(ctx, accessToken, orgID, jobIDs)
	if err != nil {
		return nil, fmt.Errorf("fetch contents: %w", err)
	}

	jobs := make([]model.Job, 0, len(contents))
	for _, c := range contents {
		job := c.toJob(f.searchQuery)

		propCount, err := f.fetchProposalCount(ctx, accessToken, orgID, c.ID)
		if err != nil {
			f.logger.Warn("failed to fetch proposal count", "job_id", c.ID, "error", err)
		} else {
			job.ProposalCount = propCount
		}

		jobs = append(jobs, job)
	}

	return jobs, nil
}

func (f *GraphQLFetcher) searchAll(ctx context.Context, accessToken, orgID string) ([]string, error) {
	var allIDs []string
	after := ""
	page := 0

	for page < f.maxPages {
		page++
		f.logger.Debug("graphql search page", "page", page, "after", after)

		query := buildSearchQuery(f.searchQuery, 50, after)
		resp, err := executeGraphQL(f.tokenMgr.client, f.graphqlURL, accessToken, orgID, query)
		if err != nil {
			return nil, err
		}

		var data searchData
		if err := json.Unmarshal(resp.Data, &data); err != nil {
			return nil, fmt.Errorf("decode search response: %w", err)
		}

		for _, edge := range data.MarketplaceJobPostingsSearch.Edges {
			allIDs = append(allIDs, edge.Node.ID)
		}

		if !data.MarketplaceJobPostingsSearch.PageInfo.HasNextPage {
			break
		}
		after = data.MarketplaceJobPostingsSearch.PageInfo.EndCursor
	}

	f.logger.Debug("graphql search complete", "total_ids", len(allIDs))
	return allIDs, nil
}

func (f *GraphQLFetcher) fetchContents(ctx context.Context, accessToken, orgID string, ids []string) ([]jobContent, error) {
	var allContents []jobContent

	for i := 0; i < len(ids); i += 50 {
		end := i + 50
		if end > len(ids) {
			end = len(ids)
		}
		batch := ids[i:end]

		query := buildContentsQuery(batch)
		resp, err := executeGraphQL(f.tokenMgr.client, f.graphqlURL, accessToken, orgID, query)
		if err != nil {
			return nil, err
		}

		var wrapper struct {
			MarketplaceJobPostingsContents []jobContent `json:"marketplaceJobPostingsContents"`
		}
		if err := json.Unmarshal(resp.Data, &wrapper); err != nil {
			return nil, fmt.Errorf("decode contents response: %w", err)
		}

		allContents = append(allContents, wrapper.MarketplaceJobPostingsContents...)
	}
	return allContents, nil
}

func (f *GraphQLFetcher) fetchProposalCount(ctx context.Context, accessToken, orgID, jobID string) (int, error) {
	query := buildActivityQuery(jobID)
	resp, err := executeGraphQL(f.tokenMgr.client, f.graphqlURL, accessToken, orgID, query)
	if err != nil {
		return -1, err
	}

	var data activityStatData
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		return -1, fmt.Errorf("decode activity response: %w", err)
	}

	if data.MarketplaceJobPosting != nil &&
		data.MarketplaceJobPosting.ActivityStat != nil &&
		data.MarketplaceJobPosting.ActivityStat.ProposalsCount != nil {
		return *data.MarketplaceJobPosting.ActivityStat.ProposalsCount, nil
	}

	return -1, nil
}
