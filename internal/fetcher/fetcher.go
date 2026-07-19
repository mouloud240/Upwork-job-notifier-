package fetcher

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/mouloud/upwork-tracker/internal/model"
)

type Fetcher interface {
	Fetch(ctx context.Context) ([]model.Job, error)
}

type RSSFetcher struct {
	client  *http.Client
	feedURL string
}

func NewRSSFetcher(feedURL string) *RSSFetcher {
	return &RSSFetcher{
		client:  &http.Client{Timeout: 30 * time.Second},
		feedURL: feedURL,
	}
}

func NewRSSFetcherWithClient(feedURL string, client *http.Client) *RSSFetcher {
	return &RSSFetcher{
		client:  client,
		feedURL: feedURL,
	}
}

func (f *RSSFetcher) Fetch(ctx context.Context) ([]model.Job, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.feedURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}

	resp, err := f.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch feed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status code: %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response body: %w", err)
	}

	return parseRSS(body)
}

func parseRSS(data []byte) ([]model.Job, error) {
	var feed rssFeed
	if err := xml.Unmarshal(data, &feed); err != nil {
		return nil, fmt.Errorf("parse RSS XML: %w", err)
	}

	jobs := make([]model.Job, 0, len(feed.Channel.Items))
	for _, item := range feed.Channel.Items {
		postedAt, err := parseRSSDate(item.PubDate)
		if err != nil {
			postedAt = time.Time{}
		}

		proposals := -1
		if item.Proposals != nil {
			proposals = *item.Proposals
		}

		jobs = append(jobs, model.Job{
			ID:            strings.TrimSpace(item.GUID),
			Title:         strings.TrimSpace(item.Title),
			Description:   strings.TrimSpace(item.Description),
			URL:           strings.TrimSpace(item.Link),
			PostedAt:      postedAt,
			ProposalCount: proposals,
		})
	}

	return jobs, nil
}

var rssDateFormats = []string{
	time.RFC1123Z,
	time.RFC1123,
	time.RFC822Z,
	time.RFC822,
	"Mon, 02 Jan 2006 15:04:05 -0700",
	"Mon, 02 Jan 2006 15:04:05 MST",
}

func parseRSSDate(s string) (time.Time, error) {
	for _, f := range rssDateFormats {
		if t, err := time.Parse(f, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unable to parse date: %s", s)
}

type rssFeed struct {
	XMLName xml.Name  `xml:"rss"`
	Channel rssChannel `xml:"channel"`
}

type rssChannel struct {
	Items []rssItem `xml:"item"`
}

type rssItem struct {
	Title       string `xml:"title"`
	Link        string `xml:"link"`
	Description string `xml:"description"`
	GUID        string `xml:"guid"`
	PubDate     string `xml:"pubDate"`
	Proposals   *int   `xml:"http://www.upwork.com/rss proposals"`
}
