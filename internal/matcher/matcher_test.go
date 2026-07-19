package matcher

import (
	"testing"
	"time"

	"github.com/mouloud/upwork-tracker/internal/config"
	"github.com/mouloud/upwork-tracker/internal/model"
)

func intPtr(n int) *int { return &n }

func TestMatch_BasicKeyword(t *testing.T) {
	job := model.Job{Title: "Looking for Go Developer"}
	rules := []config.Rule{
		{Name: "go", Keywords: []string{"go"}},
	}

	result := Match(job, rules, time.Now())
	if len(result) != 1 {
		t.Fatalf("expected 1 match, got %d", len(result))
	}
	if result[0].Name != "go" {
		t.Errorf("expected rule 'go', got %q", result[0].Name)
	}
}

func TestMatch_CaseInsensitive(t *testing.T) {
	job := model.Job{Title: "Looking for GO Developer"}
	rules := []config.Rule{
		{Name: "go", Keywords: []string{"go"}},
	}

	result := Match(job, rules, time.Now())
	if len(result) != 1 {
		t.Fatalf("expected 1 match, got %d", len(result))
	}
}

func TestMatch_ExcludeWins(t *testing.T) {
	job := model.Job{Title: "Senior Go Developer"}
	rules := []config.Rule{
		{Name: "go", Keywords: []string{"go"}, ExcludeKeywords: []string{"senior"}},
	}

	result := Match(job, rules, time.Now())
	if len(result) != 0 {
		t.Fatalf("expected 0 matches (excluded), got %d", len(result))
	}
}

func TestMatch_OrLogic(t *testing.T) {
	job := model.Job{Title: "Golang React Developer"}
	rules := []config.Rule{
		{Name: "multi", Keywords: []string{"golang", "react"}},
	}

	result := Match(job, rules, time.Now())
	if len(result) != 1 {
		t.Fatalf("expected 1 match (OR logic), got %d", len(result))
	}
}

func TestMatch_EmptyKeywords(t *testing.T) {
	job := model.Job{Title: "Go Developer"}
	rules := []config.Rule{
		{Name: "empty", Keywords: []string{}},
		{Name: "go", Keywords: []string{"go"}},
	}

	result := Match(job, rules, time.Now())
	if len(result) != 1 {
		t.Fatalf("expected 1 match (empty rule skipped), got %d", len(result))
	}
	if result[0].Name != "go" {
		t.Errorf("expected rule 'go', got %q", result[0].Name)
	}
}

func TestMatch_DescriptionMatch(t *testing.T) {
	job := model.Job{
		Title:       "Looking for developer",
		Description: "Must know Go programming language",
	}
	rules := []config.Rule{
		{Name: "go", Keywords: []string{"go"}},
	}

	result := Match(job, rules, time.Now())
	if len(result) != 1 {
		t.Fatalf("expected 1 match (in description), got %d", len(result))
	}
}

func TestMatch_AgeFilter_ExceedsMaxAge(t *testing.T) {
	postedAt := time.Now().Add(-48 * time.Hour)
	job := model.Job{Title: "Go Developer", PostedAt: postedAt}
	rules := []config.Rule{
		{Name: "go", Keywords: []string{"go"}, MaxAge: "24h"},
	}

	result := Match(job, rules, time.Now())
	if len(result) != 0 {
		t.Fatalf("expected 0 matches (age exceeded), got %d", len(result))
	}
}

func TestMatch_AgeFilter_WithinMaxAge(t *testing.T) {
	postedAt := time.Now().Add(-12 * time.Hour)
	job := model.Job{Title: "Go Developer", PostedAt: postedAt}
	rules := []config.Rule{
		{Name: "go", Keywords: []string{"go"}, MaxAge: "24h"},
	}

	result := Match(job, rules, time.Now())
	if len(result) != 1 {
		t.Fatalf("expected 1 match (within age), got %d", len(result))
	}
}

func TestMatch_ProposalFilter_ExceedsMax(t *testing.T) {
	job := model.Job{Title: "Go Developer", ProposalCount: 20}
	rules := []config.Rule{
		{Name: "go", Keywords: []string{"go"}, MaxProposals: intPtr(15)},
	}

	result := Match(job, rules, time.Now())
	if len(result) != 0 {
		t.Fatalf("expected 0 matches (proposals exceeded), got %d", len(result))
	}
}

func TestMatch_ProposalFilter_WithinMax(t *testing.T) {
	job := model.Job{Title: "Go Developer", ProposalCount: 5}
	rules := []config.Rule{
		{Name: "go", Keywords: []string{"go"}, MaxProposals: intPtr(15)},
	}

	result := Match(job, rules, time.Now())
	if len(result) != 1 {
		t.Fatalf("expected 1 match (within max proposals), got %d", len(result))
	}
}

func TestMatch_ProposalFilter_UnknownSkips(t *testing.T) {
	job := model.Job{Title: "Go Developer", ProposalCount: -1}
	rules := []config.Rule{
		{Name: "go", Keywords: []string{"go"}, MaxProposals: intPtr(10)},
	}

	result := Match(job, rules, time.Now())
	if len(result) != 1 {
		t.Fatalf("expected 1 match (unknown proposals skips filter), got %d", len(result))
	}
}

func TestMatch_EmptyMaxAge_NoFilter(t *testing.T) {
	postedAt := time.Now().Add(-72 * time.Hour)
	job := model.Job{Title: "Go Developer", PostedAt: postedAt}
	rules := []config.Rule{
		{Name: "go", Keywords: []string{"go"}, MaxAge: ""},
	}

	result := Match(job, rules, time.Now())
	if len(result) != 1 {
		t.Fatalf("expected 1 match (no age limit), got %d", len(result))
	}
}

func TestMatch_MultipleRules(t *testing.T) {
	job := model.Job{Title: "Looking for Go Developer with React experience"}
	rules := []config.Rule{
		{Name: "go", Keywords: []string{"go"}},
		{Name: "react", Keywords: []string{"react"}},
		{Name: "python", Keywords: []string{"python"}},
	}

	result := Match(job, rules, time.Now())
	if len(result) != 2 {
		t.Fatalf("expected 2 matches, got %d", len(result))
	}
}

func TestMatch_ExcludePartialWord_DoesNotMatch(t *testing.T) {
	job := model.Job{Title: "Senior Go Developer"}
	rules := []config.Rule{
		{Name: "go", Keywords: []string{"senior", "go"}, ExcludeKeywords: []string{"senior"}},
	}

	// Even though "senior" is an include keyword, the exclude should block the whole rule
	result := Match(job, rules, time.Now())
	if len(result) != 0 {
		t.Fatalf("expected 0 matches (exclude blocks rule), got %d", len(result))
	}
}

func TestMatch_ZeroPostedAt_PassesAgeFilter(t *testing.T) {
	job := model.Job{Title: "Go Developer", PostedAt: time.Time{}}
	rules := []config.Rule{
		{Name: "go", Keywords: []string{"go"}, MaxAge: "1h"},
	}

	result := Match(job, rules, time.Now())
	if len(result) != 1 {
		t.Fatalf("expected 1 match (zero time passes age filter), got %d", len(result))
	}
}
