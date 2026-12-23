package jobs

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

var noon = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)

func day(back int) *time.Time { t := noon.AddDate(0, 0, -back); return &t }

func TestSearch_Reject(t *testing.T) {
	s := Search{
		Titles: []string{"Go Developer"}, Excluded: []string{"intern"}, PostedWithin: 7, EmploymentTypes: []string{"permanent"},
		WorkModes: []string{"remote"}, MinSalary: 60_000, MinDayRate: 500, MinMonths: 6,
	}
	fits := Posting{Title: "Senior Developer (Go)", Company: "Internal Tools", Posted: day(3), EmploymentType: "permanent", WorkMode: "remote", SalaryMax: 70_000}
	for name, c := range map[string]struct {
		change func(*Posting)
		want   string
	}{
		"fits, words in another order":     {func(*Posting) {}, ""},
		"wanted title only in the text":    {func(p *Posting) { p.Title, p.Description = "Engineer", "We need a Go developer." }, ""},
		"nothing stated rules nothing out": {func(p *Posting) { *p = Posting{Title: "Go Developer"} }, ""},
		"excluded word":                    {func(p *Posting) { p.Description = "An intern role" }, OutExcluded},
		"old":                              {func(p *Posting) { p.Posted = day(9) }, OutStale},
		"title":                            {func(p *Posting) { p.Title = "Google Ads Developer" }, OutTitle},
		"type":                             {func(p *Posting) { p.EmploymentType = "contract" }, OutType},
		"mode":                             {func(p *Posting) { p.WorkMode = "office" }, OutMode},
		"day rate":                         {func(p *Posting) { p.DayRateMax = 400 }, OutDayRate},
		"months":                           {func(p *Posting) { p.Months = 3 }, OutMonths},
		"salary":                           {func(p *Posting) { p.SalaryMax = 50_000 }, OutSalary},
	} {
		p := fits
		c.change(&p)
		if got := s.Reject(p, noon); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

func TestSearch_Score(t *testing.T) {
	cv := Keywords("Built PostgreSQL and Docker platforms with Kubernetes, Terraform and gRPC services.")
	s := Search{Titles: []string{"Go Developer"}, Skills: []string{"Go", "PostgreSQL", "Docker"}}
	good := s.Score(Posting{Title: "Go Developer", Description: "Go services on PostgreSQL and Docker.", SalaryMin: 1, WorkMode: "remote"}, cv)
	if !good.Recommended || good.Score != 100 || len(good.Risks) != 0 {
		t.Errorf("a job with everything: %+v", good)
	}
	poor := s.Score(Posting{Title: "Go Developer", Description: "Selling insurance to customers by telephone."}, cv)
	if poor.Recommended || len(poor.Risks) != 2 {
		t.Errorf("a job with only the title in common: %+v", poor)
	}
	if m := (Search{Titles: []string{"Baker"}}).Score(Posting{Title: "Baker"}, nil); !m.Recommended || m.Score != 65 {
		t.Errorf("without a CV and skills the title has to be enough: %+v", m)
	}
	// Padding a description with other words must not take a good match away.
	long := s.Score(Posting{Title: "Go Developer", Description: "Go, PostgreSQL, Docker. " + strings.Repeat("Lorem ipsumdolor sitamet consectetur ", 80)}, cv)
	if !long.Recommended {
		t.Errorf("a long description: %+v", long)
	}
}

func TestSearch_Clean(t *testing.T) {
	s := DefaultSearch()
	s.Titles = []string{" Go   Developer ", "go developer", ""}
	if err := s.Clean(); err != nil || len(s.Titles) != 1 || s.Titles[0] != "Go Developer" {
		t.Fatalf("%v %v", err, s.Titles)
	}
	for name, change := range map[string]func(*Search){
		"titles": func(s *Search) { s.Titles = []string{"a", "b", "c", "d", "e", "f"} }, "long": func(s *Search) { s.Skills = []string{strings.Repeat("x", 81)} },
		"days": func(s *Search) { s.PostedWithin = 0 }, "type": func(s *Search) { s.EmploymentTypes = []string{"slave"} }, "pay": func(s *Search) { s.MinSalary = -1 },
	} {
		bad := DefaultSearch()
		if change(&bad); bad.Clean() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestSchedule_ClockChanges(t *testing.T) {
	at := func(zone, clock, day string) string {
		s := Schedule{Enabled: true, Time: clock, Zone: zone}
		d, _ := time.Parse(time.DateOnly, day)
		for _, o := range s.Past(d.Add(40*time.Hour), d.Add(-48*time.Hour)) {
			if o.Day == day {
				return o.At.UTC().Format("2006-01-02 15:04")
			}
		}
		return "none"
	}
	for _, c := range [][4]string{
		{"Europe/London", "10:00", "2026-07-01", "2026-07-01 09:00"},
		{"Europe/London", "10:00", "2026-12-01", "2026-12-01 10:00"},
		{"Europe/London", "01:30", "2026-03-29", "2026-03-29 01:00"},       // 01:00 to 02:00 is missing: the first valid time
		{"Europe/London", "01:30", "2026-10-25", "2026-10-25 00:30"},       // it comes twice: the first
		{"America/New_York", "02:30", "2026-03-08", "2026-03-08 07:00"},    // the same on another continent
		{"Australia/Lord_Howe", "02:15", "2026-10-04", "2026-10-03 15:30"}, // a clock change of half an hour
		{"Pacific/Kiritimati", "00:00", "2026-01-02", "2026-01-01 10:00"},  // the first minute of a day, far from UTC
	} {
		if got := at(c[0], c[1], c[2]); got != c[3] {
			t.Errorf("%s %s on %s: got %s, want %s", c[0], c[1], c[2], got, c[3])
		}
	}
}

func TestSchedule_PastAndNext(t *testing.T) {
	s := Schedule{Enabled: true, Time: "10:00", Zone: "Europe/London"}
	past := s.Past(noon, noon.Add(-51*time.Hour))
	if len(past) != 3 || past[0].Day != "2026-12-23" || past[2].Day != "2026-12-21" {
		t.Errorf("past: %v", past)
	}
	if got := s.Past(noon, noon.Add(-time.Hour)); len(got) != 0 {
		t.Errorf("a schedule made after today's time must wait for tomorrow, got %v", got)
	}
	if next, ok := s.Next(noon); !ok || next.UTC().Format("02 15:04") != "24 10:00" {
		t.Errorf("next: %v %v", next, ok)
	}
	if _, ok := (Schedule{Time: "10:00", Zone: "Europe/London"}).Next(noon); ok {
		t.Error("a schedule that is off has no next run")
	}
	for _, bad := range []Schedule{{Time: "25:00", Zone: "UTC"}, {Time: "10:00"}, {Time: "10:00", Zone: "Mars/Base"}, {Time: "10:00", Zone: "../../etc/passwd"}, {Time: "10:00", Zone: "Local"}} {
		if bad.Check() == nil {
			t.Errorf("%+v was accepted", bad)
		}
	}
}

func TestParseImport(t *testing.T) {
	list, skipped, clearFirst, err := ParseImport([]byte(`{"clearFirst": true, "jobs": [
		{"jk": "abc", "jobTitle": "Go <b>Developer</b>", "companyName": "A &amp; B", "formattedLocation": "Remote in Leeds", "dayRateMax": 600, "snippet": "Outside IR35"},
		{"title": "Baker", "company": "C", "url": "javascript:alert(1)", "employmentType": "Full-time", "postedDate": "2026-12-20"},
		{"title": "No company"}, "not an object", {"jk": "abc", "title": "Again", "company": "A"}
	]}`), noon)
	if err != nil || skipped != 3 || !clearFirst || len(list) != 2 {
		t.Fatalf("%v, %d skipped, clear %v: %+v", err, skipped, clearFirst, list)
	}
	a, b := list[0], list[1]
	if a.Title != "Go Developer" || a.Company != "A & B" || a.WorkMode != "remote" || a.EmploymentType != "contract" || a.URL != "https://uk.indeed.com/viewjob?jk=abc" || !a.Posted.Equal(noon) {
		t.Errorf("first: %+v", a)
	}
	if b.URL != "" || b.EmploymentType != "permanent" || b.ExternalID == "" || b.Posted.Day() != 20 {
		t.Errorf("second: %+v", b)
	}
	if list, _, _, err := ParseImport([]byte(`[{"title": "T", "company": "C"}]`), noon); err != nil || len(list) != 1 {
		t.Errorf("a plain list: %v %v", list, err)
	}
	for _, bad := range []string{"", "{}", "[]", "nonsense", `[{"title": "x"}]`} {
		if _, _, _, err := ParseImport([]byte(bad), noon); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestReed(t *testing.T) {
	var asked []string
	status := http.StatusOK
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("the-key:")) || r.URL.Path != "/api/1.0/search" {
			t.Errorf("asked %s with %q", r.URL, r.Header.Get("Authorization"))
		}
		asked = append(asked, r.URL.Query().Get("keywords")+"@"+r.URL.Query().Get("locationName"))
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"totalResults": 2, "results": [
			{"jobId": 7, "jobTitle": "Go Developer", "employerName": "Acme", "locationName": "Leeds", "minimumSalary": 60000.0, "maximumSalary": 70000, "salaryType": "per annum", "date": "21/12/2026", "jobDescription": "Hybrid. &pound;", "jobUrl": "https://www.reed.co.uk/jobs/go/7", "contractType": "Permanent", "fullTime": true},
			{"jobId": 8, "jobTitle": "Contractor", "employerName": "B", "minimumSalary": 500, "maximumSalary": 550, "salaryType": "per day", "jobUrl": "https://evil.example/8"}]}`))
	}))
	defer ts.Close()
	reed := NewReedAt(ts.URL + "/api/1.0")
	list, err := reed.Find(context.Background(), "the-key", Search{Titles: []string{"Go Developer", "Baker"}, Location: "Leeds", RadiusMiles: 10})
	if err != nil || len(list) != 2 || strings.Join(asked, " ") != "Go Developer@Leeds Baker@Leeds" {
		t.Fatalf("%v %v %+v", err, asked, list)
	}
	if a := list[0]; a.SalaryMax != 70000 || a.WorkMode != "hybrid" || a.EmploymentType != "permanent" || a.Posted == nil || a.Posted.Day() != 21 || a.Description != "Hybrid. £" {
		t.Errorf("first: %+v", a)
	}
	if b := list[1]; b.DayRateMax != 550 || b.SalaryMax != 0 || b.EmploymentType != "contract" || b.URL != "https://www.reed.co.uk/jobs/8" {
		t.Errorf("second: %+v", b)
	}
	if _, err := reed.Find(context.Background(), "the-key", Search{}); err == nil {
		t.Error("a search for nothing was sent")
	}
	status = http.StatusUnauthorized
	if _, err := reed.Find(context.Background(), "the-key", Search{Titles: []string{"x"}}); !errors.Is(err, ErrKey) {
		t.Errorf("a wrong key: %v", err)
	}
	ts.Close()
	if _, err := reed.Find(context.Background(), "the-key", Search{Titles: []string{"secret plan"}}); err == nil || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "the-key") {
		t.Errorf("the error must not hold the search or the key: %v", err)
	}
}

func TestReportAndDigest(t *testing.T) {
	results := []Result{
		{New: true, Posting: Posting{Title: "Dev](https://evil.example) # x", Company: "A*", URL: "https://a.example/>x", SalaryMin: 60000, SalaryMax: 1234567}, Match: Match{Score: 80, Recommended: true, Reasons: []string{"The title fits"}}},
		{New: false, Posting: Posting{Title: "Seen before", Company: "B"}, Match: Match{Score: 70, Recommended: true}},
		{New: true, State: "hidden", Posting: Posting{Title: "Hidden", Company: "B"}, Match: Match{Score: 70, Recommended: true}},
	}
	report := Report(noon, []SourceStatus{{Source: "reed", Status: "failed", Note: "Reed could not be reached"}}, results, map[string]int{OutTitle: 2, OutStale: 5})
	for _, want := range []string{`[Dev\](https://evil.example) \# x](<https://a.example/%3Ex>), A\*`, "£60,000 to £1,234,567 a year", "3 jobs fit, 3 recommended", "**Reed**: failed", "- too old: 5\n- another job title: 2"} {
		if !strings.Contains(report, want) {
			t.Errorf("the report has no %q:\n%s", want, report)
		}
	}
	if one := Report(noon, nil, results[:1], nil); !strings.Contains(one, "## 1 job fits, 1 recommended") {
		t.Errorf("one job: %s", one)
	}
	if d := Digest(results, 5); !strings.HasPrefix(d, "1. Dev") || strings.Contains(d, "Seen") || strings.Contains(d, "Hidden") {
		t.Errorf("digest: %q", d)
	}
}
