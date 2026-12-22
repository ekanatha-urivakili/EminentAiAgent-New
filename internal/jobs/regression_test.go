package jobs

import "testing"

func TestScoreListing_MatchesWholeWords(t *testing.T) {
	r := ScoreListing(Criteria{RequiredSkills: []string{"Go", "Java", "C", "C++", ".NET", "", "go"}, ExcludedTerms: []string{"intern"}},
		Listing{Title: "Internal tools", Description: "Google JavaScript, C++ and .NET"})
	if r.Recommendation == "reject" && len(r.Risks) > 0 {
		t.Fatalf("'intern' must not match 'Internal': %+v", r)
	}
	if len(r.MatchedSkills) != 2 || r.Score != 40 {
		t.Fatalf("want only C++ and .NET out of 5 distinct skills, got %+v", r)
	}
}
