package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	reedAPI      = "https://www.reed.co.uk/api/1.0"
	reedPage     = 100 // the most that Reed gives at once
	maxReedReply = 4 << 20
)

// ErrKey means that Reed does not accept the key. Trying again does not help.
var ErrKey = errors.New("Reed did not accept the key")

// Reed reads job postings from the API of reed.co.uk. Its address is fixed, so a key can go nowhere else.
type Reed struct {
	base string
	http *http.Client
}

// NewReed returns the client for the real address.
func NewReed() *Reed { return NewReedAt(reedAPI) }

// NewReedAt is for tests, which have their own server.
func NewReedAt(base string) *Reed {
	return &Reed{base: base, http: &http.Client{
		Timeout: 20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { // the key must not follow a redirect
			return http.ErrUseLastResponse
		},
	}}
}

type reedReply struct {
	Results []struct {
		JobID        int64    `json:"jobId"`
		Title        string   `json:"jobTitle"`
		Employer     string   `json:"employerName"`
		Location     string   `json:"locationName"`
		MinSalary    *float64 `json:"minimumSalary"`
		MaxSalary    *float64 `json:"maximumSalary"`
		SalaryType   string   `json:"salaryType"`
		Description  string   `json:"jobDescription"`
		URL          string   `json:"jobUrl"`
		Date         string   `json:"date"`
		DatePosted   string   `json:"datePosted"`
		ContractType string   `json:"contractType"`
		PartTime     bool     `json:"partTime"`
		FullTime     bool     `json:"fullTime"`
	} `json:"results"`
}

// Find returns the postings for all titles of a search, each once.
func (r *Reed) Find(ctx context.Context, key string, s Search) ([]Posting, error) {
	titles := s.Titles
	if len(titles) == 0 {
		titles = []string{strings.Join(s.Skills[:min(len(s.Skills), 5)], " ")}
	}
	if titles[0] == "" {
		return nil, errors.New("add a job title or a skill to search for")
	}
	seen := map[string]bool{}
	out := []Posting{}
	for _, title := range titles {
		page, err := r.page(ctx, key, title, s)
		if err != nil {
			return nil, err
		}
		for _, p := range page {
			if !seen[p.ExternalID] {
				seen[p.ExternalID] = true
				out = append(out, p)
			}
		}
	}
	return out, nil
}

func (r *Reed) page(ctx context.Context, key, keywords string, s Search) ([]Posting, error) {
	address, err := BuildReedSearchURL(r.base, keywords, s.Location, s.RadiusMiles)
	if err != nil {
		return nil, err
	}
	if s.Location == "" {
		address, _ = BuildReedSearchURL(r.base, keywords, "", 0) // a distance from nowhere
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address+"&resultsToTake="+strconv.Itoa(reedPage), nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(key, "")
	req.Header.Set("Accept", "application/json")
	resp, err := r.http.Do(req)
	if err != nil {
		// The error of the client names the address with the search in it, which does not belong in a log.
		return nil, errors.New("Reed could not be reached")
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return nil, ErrKey
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("Reed answered with status %d", resp.StatusCode)
	}
	var reply reedReply
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxReedReply)).Decode(&reply); err != nil {
		return nil, errors.New("the answer of Reed could not be read")
	}
	out := make([]Posting, 0, len(reply.Results))
	for _, j := range reply.Results {
		if j.JobID == 0 || j.Title == "" {
			continue
		}
		p := Posting{
			Source: "reed", ExternalID: strconv.FormatInt(j.JobID, 10), Title: j.Title, Company: j.Employer, Location: j.Location,
			URL: j.URL, Description: j.Description,
		}
		low, high := whole(j.MinSalary), whole(j.MaxSalary)
		switch pay := strings.ToLower(j.SalaryType); {
		case strings.Contains(pay, "day"):
			p.DayRateMin, p.DayRateMax = low, high
		case pay == "" || strings.Contains(pay, "annum") || strings.Contains(pay, "year"):
			p.SalaryMin, p.SalaryMax = low, high
		} // pay by the hour or week cannot be compared with either
		switch kind := strings.ToLower(j.ContractType); {
		case strings.Contains(kind, "contract"):
			p.EmploymentType = "contract"
		case strings.Contains(kind, "temp"):
			p.EmploymentType = "temporary"
		case j.PartTime && !j.FullTime:
			p.EmploymentType = "part-time"
		case strings.Contains(kind, "permanent"):
			p.EmploymentType = "permanent"
		}
		for _, date := range []string{j.DatePosted, j.Date} {
			if t, err := time.Parse("02/01/2006", date); err == nil {
				p.Posted = &t
				break
			}
		}
		if u, err := url.Parse(p.URL); err != nil || u.Scheme != "https" || (u.Hostname() != "reed.co.uk" && !strings.HasSuffix(u.Hostname(), ".reed.co.uk")) {
			p.URL = "https://www.reed.co.uk/jobs/" + p.ExternalID
		}
		out = append(out, p.tidy())
	}
	return out, nil
}

func whole(v *float64) int {
	if v == nil || *v < 0 || *v > 100_000_000 {
		return 0
	}
	return int(*v)
}
