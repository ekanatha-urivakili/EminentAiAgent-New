package jobs

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Criteria defines user job-search filter and scoring preferences.
type Criteria struct {
	RequiredSkills []string `json:"required_skills"`
	ExcludedTerms  []string `json:"excluded_terms"`
	MinSalary      int      `json:"min_salary"`
}

// Listing represents a normalized job post from Reed, Indeed, or Gmail ingest.
type Listing struct {
	ExternalID  string `json:"external_id"`
	Source      string `json:"source"`
	Title       string `json:"title"`
	Company     string `json:"company"`
	Description string `json:"description"`
	SalaryMax   int    `json:"salary_max"`
	URL         string `json:"url"`
}

// ScoreResult is a deterministic, zero-hallucination scoring outcome.
type ScoreResult struct {
	Score          float64  `json:"score"`
	Recommendation string   `json:"recommendation"` // strong_match | match | reject
	MatchedSkills  []string `json:"matched_skills"`
	Risks          []string `json:"risks"`
}

// ScoreListing evaluates a job listing deterministically in Go without requiring GPU inference.
func ScoreListing(c Criteria, l Listing) ScoreResult {
	haystack := strings.ToLower(l.Title + " " + l.Description)
	res := ScoreResult{
		MatchedSkills: make([]string, 0),
		Risks:         make([]string, 0),
	}

	for _, ex := range c.ExcludedTerms {
		ex = strings.TrimSpace(strings.ToLower(ex))
		if containsTerm(haystack, ex) {
			res.Recommendation = "reject"
			res.Risks = append(res.Risks, "excluded term matched: "+ex)
			return res
		}
	}

	// Blank and duplicate skills must not skew the denominator.
	skills := make(map[string]string, len(c.RequiredSkills))
	for _, skill := range c.RequiredSkills {
		if key := strings.ToLower(strings.TrimSpace(skill)); key != "" {
			skills[key] = strings.TrimSpace(skill)
		}
	}
	if len(skills) > 0 {
		for s, label := range skills {
			if containsTerm(haystack, s) {
				res.MatchedSkills = append(res.MatchedSkills, label)
			}
		}
		slices.Sort(res.MatchedSkills)
		res.Score = float64(len(res.MatchedSkills)) / float64(len(skills)) * 100.0
	} else {
		res.Score = 50.0
	}

	if c.MinSalary > 0 && l.SalaryMax > 0 && l.SalaryMax < c.MinSalary {
		res.Risks = append(res.Risks, fmt.Sprintf("salary %d below minimum %d", l.SalaryMax, c.MinSalary))
		res.Score *= 0.6
	}

	switch {
	case res.Score >= 75:
		res.Recommendation = "strong_match"
	case res.Score >= 40:
		res.Recommendation = "match"
	default:
		res.Recommendation = "reject"
	}
	return res
}

// containsTerm reports whether term occurs in text as a whole word, so "go" does not match
// "google" and "intern" does not match "internal". It also works for terms such as "c++" and ".net".
func containsTerm(text, term string) bool {
	if term == "" {
		return false
	}
	isWord := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	first, _ := utf8.DecodeRuneInString(term)
	last, _ := utf8.DecodeLastRuneInString(term)
	for from := 0; ; {
		i := strings.Index(text[from:], term)
		if i < 0 {
			return false
		}
		start, end := from+i, from+i+len(term)
		before, _ := utf8.DecodeLastRuneInString(text[:start])
		after, _ := utf8.DecodeRuneInString(text[end:])
		// "c" must not match inside "c++" or "c#".
		if !(isWord(first) && isWord(before)) && !(isWord(last) && (isWord(after) || after == '+' || after == '#')) {
			return true
		}
		_, size := utf8.DecodeRuneInString(text[start:])
		from = start + size
	}
}

// BuildReedSearchURL constructs the Reed API search URL cleanly without dropping the /api/1.0/ path segment
// (fixes legacy F25 leading-slash URL bug).
func BuildReedSearchURL(baseURL, keywords, location string, distanceMiles int) (string, error) {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = "https://www.reed.co.uk/api/1.0"
	}
	baseURL = strings.TrimRight(baseURL, "/") + "/search"
	u, err := url.Parse(baseURL)
	if err != nil {
		return "", err
	}
	q := u.Query()
	if keywords != "" {
		q.Set("keywords", keywords)
	}
	if location != "" {
		q.Set("locationName", location)
	}
	if distanceMiles > 0 {
		q.Set("distancefromlocation", fmt.Sprintf("%d", distanceMiles))
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}
