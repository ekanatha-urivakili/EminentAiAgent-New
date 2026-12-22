package jobs

import (
	"strings"
	"testing"
)

func TestScoreListing_DeterministicAndExclusionSafe(t *testing.T) {
	c := Criteria{
		RequiredSkills: []string{"Go", "PostgreSQL", "Docker"},
		ExcludedTerms:  []string{"unpaid"},
		MinSalary:      90000,
	}

	strong := ScoreListing(c, Listing{
		Title:       "Principal Go Engineer",
		Description: "Building PostgreSQL and Docker services in Go.",
		SalaryMax:   120000,
	})
	if strong.Recommendation != "strong_match" || strong.Score < 99 {
		t.Fatalf("expected strong_match, got %+v", strong)
	}

	rejected := ScoreListing(c, Listing{
		Title:       "Unpaid Go Intern",
		Description: "Go PostgreSQL Docker",
	})
	if rejected.Recommendation != "reject" {
		t.Fatalf("expected reject on excluded term, got %+v", rejected)
	}
}

func TestBuildReedSearchURL_PreservesAPIBasePath(t *testing.T) {
	got, err := BuildReedSearchURL("https://www.reed.co.uk/api/1.0", "golang", "London", 15)
	if err != nil {
		t.Fatalf("BuildReedSearchURL failed: %v", err)
	}
	if !strings.HasPrefix(got, "https://www.reed.co.uk/api/1.0/search?") {
		t.Fatalf("Reed API base path dropped: %s", got)
	}
}
