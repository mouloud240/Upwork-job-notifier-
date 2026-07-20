package fetcher

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/mouloud/upwork-tracker/internal/model"
)

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
}

type graphqlRequest struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables,omitempty"`
}

type graphqlResponse struct {
	Data   json.RawMessage `json:"data"`
	Errors []graphqlError  `json:"errors,omitempty"`
}

type graphqlError struct {
	Message   string         `json:"message"`
	Locations []graphqlLoc   `json:"locations,omitempty"`
	Path      []string       `json:"path,omitempty"`
}

type graphqlLoc struct {
	Line   int `json:"line"`
	Column int `json:"column"`
}

func (e graphqlError) Error() string {
	return e.Message
}

type searchPageInfo struct {
	HasNextPage bool   `json:"hasNextPage"`
	EndCursor   string `json:"endCursor"`
}

type searchEdge struct {
	Node searchNode `json:"node"`
}

type searchNode struct {
	ID string `json:"id"`
}

type searchData struct {
	MarketplaceJobPostingsSearch struct {
		TotalCount int            `json:"totalCount"`
		Edges      []searchEdge   `json:"edges"`
		PageInfo   searchPageInfo `json:"pageInfo"`
	} `json:"marketplaceJobPostingsSearch"`
}

type jobContent struct {
	ID                string `json:"id"`
	Title             string `json:"title"`
	Description       string `json:"description"`
	PublishedDateTime string `json:"publishedDateTime"`
}

func (jc jobContent) toJob(searchQuery string) model.Job {
	postedAt, _ := time.Parse(time.RFC3339, jc.PublishedDateTime)
	return model.Job{
		ID:            jc.ID,
		Title:         jc.Title,
		Description:   jc.Description,
		URL:           buildJobURL(jc.ID),
		PostedAt:      postedAt,
		ProposalCount: -1,
	}
}

type activityStatData struct {
	MarketplaceJobPosting *struct {
		ID            string `json:"id"`
		ActivityStat  *struct {
			ProposalsCount *int `json:"proposalsCount"`
		} `json:"activityStat,omitempty"`
	} `json:"marketplaceJobPosting"`
}

func buildJobURL(jobID string) string {
	id := strings.TrimPrefix(jobID, "~")
	return fmt.Sprintf("https://www.upwork.com/jobs/%s", id)
}

func buildSearchQuery(searchQuery string, first int, after string) graphqlRequest {
	return graphqlRequest{
		Query: `
query SearchJobs($searchQuery: String!, $first: Int, $after: String) {
  marketplaceJobPostingsSearch(
    marketPlaceJobFilter: {searchQuery: $searchQuery}
    searchType: USER
    first: $first
    after: $after
  ) {
    totalCount
    edges {
      node {
        id
      }
    }
    pageInfo {
      hasNextPage
      endCursor
    }
  }
}`,
		Variables: map[string]any{
			"searchQuery": searchQuery,
			"first":       first,
			"after":       after,
		},
	}
}

func buildContentsQuery(ids []string) graphqlRequest {
	return graphqlRequest{
		Query: `
query JobContents($ids: [ID!]!) {
  marketplaceJobPostingsContents(ids: $ids) {
    id
    title
    description
    publishedDateTime
  }
}`,
		Variables: map[string]any{
			"ids": ids,
		},
	}
}

func buildActivityQuery(jobID string) graphqlRequest {
	return graphqlRequest{
		Query: `
query JobActivity($id: ID!) {
  marketplaceJobPosting(id: $id) {
    id
    activityStat {
      proposalsCount
    }
  }
}`,
		Variables: map[string]any{
			"id": jobID,
		},
	}
}

func executeGraphQL(client HTTPClient, url string, token string, orgID string, req graphqlRequest) (*graphqlResponse, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal graphql request: %w", err)
	}

	httpReq, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create graphql request: %w", err)
	}

	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+token)
	if orgID != "" {
		httpReq.Header.Set("X-Upwork-API-TenantId", orgID)
	}

	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("graphql request: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read graphql response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("graphql request failed (status %d): %s", resp.StatusCode, string(respBody))
	}

	var gqlResp graphqlResponse
	if err := json.Unmarshal(respBody, &gqlResp); err != nil {
		return nil, fmt.Errorf("decode graphql response: %w", err)
	}

	if len(gqlResp.Errors) > 0 {
		return &gqlResp, &gqlResp.Errors[0]
	}

	return &gqlResp, nil
}
