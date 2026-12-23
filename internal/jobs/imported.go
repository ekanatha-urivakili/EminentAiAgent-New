package jobs

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// MaxImported is how many postings one import may hold.
const MaxImported = 1000

// importedJob takes the names that the scripts of the old app and exports of Indeed use.
type importedJob struct {
	JobID             string   `json:"jobId"`
	JobKey            string   `json:"jobkey"`
	JK                string   `json:"jk"`
	Title             string   `json:"title"`
	JobTitle          string   `json:"jobTitle"`
	Company           string   `json:"company"`
	CompanyName       string   `json:"companyName"`
	Location          string   `json:"location"`
	FormattedLocation string   `json:"formattedLocation"`
	URL               string   `json:"url"`
	JobURL            string   `json:"jobUrl"`
	EmploymentType    string   `json:"employmentType"`
	WorkMode          string   `json:"workMode"`
	SalaryMin         *float64 `json:"salaryMin"`
	SalaryMax         *float64 `json:"salaryMax"`
	DayRateMin        *float64 `json:"dayRateMin"`
	DayRateMax        *float64 `json:"dayRateMax"`
	ContractMonths    *float64 `json:"contractMonths"`
	Description       string   `json:"description"`
	JobDescription    string   `json:"jobDescription"`
	Snippet           string   `json:"snippet"`
	PostedDate        string   `json:"postedDate"`
}

// ParseImport reads postings from JSON: a list, or an object with the list in "jobs" and perhaps "clearFirst".
// Entries without a title or a company are left out and counted.
func ParseImport(raw []byte, now time.Time) (list []Posting, skipped int, clearFirst bool, err error) {
	raw = bytes.TrimSpace(raw)
	var jobs []json.RawMessage
	if len(raw) > 0 && raw[0] == '[' {
		err = json.Unmarshal(raw, &jobs)
	} else {
		var body struct {
			ClearFirst bool              `json:"clearFirst"`
			Jobs       []json.RawMessage `json:"jobs"`
		}
		err = json.Unmarshal(raw, &body)
		jobs, clearFirst = body.Jobs, body.ClearFirst
	}
	if err != nil {
		return nil, 0, false, errors.New("this is not JSON with a list of jobs")
	}
	if len(jobs) == 0 {
		return nil, 0, false, errors.New("there are no jobs in it")
	}
	if len(jobs) > MaxImported {
		return nil, 0, false, errors.New("at most 1000 jobs at once")
	}
	seen := map[string]bool{}
	for _, item := range jobs {
		var j importedJob
		if json.Unmarshal(item, &j) != nil {
			skipped++
			continue
		}
		p := Posting{
			Source: "import", ExternalID: first(j.JobID, j.JobKey, j.JK), Title: first(j.Title, j.JobTitle), Company: first(j.Company, j.CompanyName),
			Location: first(j.Location, j.FormattedLocation), URL: first(j.URL, j.JobURL), EmploymentType: employmentType(j.EmploymentType),
			WorkMode: workMode(j.WorkMode), SalaryMin: whole(j.SalaryMin), SalaryMax: whole(j.SalaryMax), DayRateMin: whole(j.DayRateMin),
			DayRateMax: whole(j.DayRateMax), Months: whole(j.ContractMonths), Description: first(j.Description, j.JobDescription, j.Snippet),
		}
		p = p.tidy()
		if p.Title == "" || p.Company == "" {
			skipped++
			continue
		}
		if u, err := url.Parse(p.URL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
			p.URL = ""
			if key := first(j.JobKey, j.JK); key != "" {
				p.URL = "https://uk.indeed.com/viewjob?jk=" + url.QueryEscape(key)
			}
		}
		if p.ExternalID == "" || len(p.ExternalID) > 200 {
			sum := sha256.Sum256([]byte(strings.ToLower(p.Title + "|" + p.Company + "|" + p.Location)))
			p.ExternalID = hex.EncodeToString(sum[:12])
		}
		p.Posted = &now // the day of the import, when the list has no date
		for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", time.DateOnly} {
			if t, err := time.Parse(layout, j.PostedDate); err == nil && !t.After(now) {
				p.Posted = &t
				break
			}
		}
		if seen[p.ExternalID] {
			skipped++
			continue
		}
		seen[p.ExternalID] = true
		list = append(list, p)
	}
	if len(list) == 0 {
		return nil, skipped, false, errors.New("none of the jobs has a title and a company")
	}
	return list, skipped, clearFirst, nil
}

func first(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

func employmentType(raw string) string {
	switch t := strings.ToLower(raw); {
	case strings.Contains(t, "contract"):
		return "contract"
	case strings.Contains(t, "temp"):
		return "temporary"
	case strings.Contains(t, "part"):
		return "part-time"
	case strings.Contains(t, "permanent"), strings.Contains(t, "full"):
		return "permanent"
	}
	return ""
}

func workMode(text string) string {
	switch t := strings.ToLower(text); {
	case containsTerm(t, "hybrid"):
		return "hybrid"
	case containsTerm(t, "remote"), containsTerm(t, "work from home"):
		return "remote"
	case containsTerm(t, "office"), containsTerm(t, "on-site"), containsTerm(t, "onsite"), containsTerm(t, "on site"):
		return "office"
	}
	return ""
}

var tags = regexp.MustCompile(`<[^<>]{0,400}>`)

// tidy turns the texts of a board into plain ones of a bounded size, and reads from them what the board does not
// state in a field of its own.
func (p Posting) tidy() Posting {
	plain := func(s string, most int) string {
		s = html.UnescapeString(tags.ReplaceAllString(s, " "))
		s = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
				return ' '
			}
			return r
		}, strings.ToValidUTF8(s, ""))
		s = strings.Join(strings.Fields(s), " ")
		if utf8.RuneCountInString(s) > most {
			s = string([]rune(s)[:most]) + "…"
		}
		return s
	}
	p.Title, p.Company, p.Location = plain(p.Title, 200), plain(p.Company, 200), plain(p.Location, 200)
	p.Description = plain(p.Description, 6000)
	if len(p.URL) > 1000 {
		p.URL = ""
	}
	if p.WorkMode == "" {
		p.WorkMode = workMode(p.Title + " " + p.Location)
	}
	if p.WorkMode == "" {
		if mode := workMode(p.Description); mode != "office" { // "our office" says nothing about the job
			p.WorkMode = mode
		}
	}
	if p.EmploymentType == "" && (p.DayRateMax > 0 || p.Months > 0 || strings.Contains(strings.ToLower(p.Title+" "+p.Description), "ir35")) {
		p.EmploymentType = "contract"
	}
	return p
}
