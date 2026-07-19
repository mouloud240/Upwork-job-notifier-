package matcher

import (
	"strings"
	"time"

	"github.com/mouloud/upwork-tracker/internal/config"
	"github.com/mouloud/upwork-tracker/internal/model"
)

func Match(job model.Job, rules []config.Rule, now time.Time) []config.Rule {
	var matched []config.Rule

	for _, rule := range rules {
		if len(rule.Keywords) == 0 {
			continue
		}

		if !passesAgeFilter(rule, job, now) {
			continue
		}

		if !passesProposalFilter(rule, job) {
			continue
		}

		matchKeywords := findMatchingKeywords(rule, job)
		if len(matchKeywords) == 0 {
			continue
		}

		matched = append(matched, rule)
	}

	return matched
}

func passesAgeFilter(rule config.Rule, job model.Job, now time.Time) bool {
	if rule.MaxAge == "" {
		return true
	}

	dur, err := time.ParseDuration(rule.MaxAge)
	if err != nil {
		return false
	}

	if job.PostedAt.IsZero() {
		return true
	}

	age := now.Sub(job.PostedAt)
	return age <= dur
}

func passesProposalFilter(rule config.Rule, job model.Job) bool {
	if rule.MaxProposals == nil {
		return true
	}

	if job.ProposalCount < 0 {
		return true
	}

	return job.ProposalCount <= *rule.MaxProposals
}

func findMatchingKeywords(rule config.Rule, job model.Job) []string {
	text := strings.ToLower(job.Title + " " + job.Description)

	matched := make([]string, 0)

	for _, kw := range rule.Keywords {
		if strings.Contains(text, strings.ToLower(kw)) {
			matched = append(matched, kw)
		}
	}

	if len(matched) == 0 {
		return nil
	}

	for _, ex := range rule.ExcludeKeywords {
		if strings.Contains(text, strings.ToLower(ex)) {
			return nil
		}
	}

	return matched
}
