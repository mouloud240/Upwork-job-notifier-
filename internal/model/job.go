package model

import "time"

type Job struct {
	ID              string    `json:"id"`
	Title           string    `json:"title"`
	Description     string    `json:"description"`
	URL             string    `json:"url"`
	PostedAt        time.Time `json:"posted_at"`
	ProposalCount   int       `json:"proposal_count"`
	MatchedKeywords []string  `json:"matched_keywords,omitempty"`
}
