package jobs

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Search is what a person looks for. Every list may be empty, which means that anything is fine.
type Search struct {
	Titles          []string `json:"titles"`
	Skills          []string `json:"skills"`
	Excluded        []string `json:"excluded"`
	Location        string   `json:"location"`
	RadiusMiles     int      `json:"radius_miles"`
	PostedWithin    int      `json:"posted_within_days"`
	EmploymentTypes []string `json:"employment_types"` // permanent, contract, temporary, part-time
	WorkModes       []string `json:"work_modes"`       // remote, hybrid, office
	MinSalary       int      `json:"min_salary"`
	MinDayRate      int      `json:"min_day_rate"`
	MinMonths       int      `json:"min_contract_months"`
}

// DefaultSearch is the starting point of a new account.
func DefaultSearch() Search {
	return Search{
		Titles: []string{}, Skills: []string{}, Excluded: []string{}, RadiusMiles: 30, PostedWithin: 7,
		EmploymentTypes: []string{}, WorkModes: []string{},
	}
}

var (
	employmentTypes = []string{"permanent", "contract", "temporary", "part-time"}
	workModes       = []string{"remote", "hybrid", "office"}
)

// Clean trims the lists and refuses values that no search can have.
func (s *Search) Clean() error {
	var err error
	list := func(name string, in []string, most int) []string {
		out := []string{}
		for _, v := range in {
			v = strings.Join(strings.Fields(v), " ")
			if v == "" || slices.ContainsFunc(out, func(o string) bool { return strings.EqualFold(o, v) }) {
				continue
			}
			if utf8.RuneCountInString(v) > 80 {
				err = fmt.Errorf("each of the %s can have at most 80 characters", name)
			}
			out = append(out, v)
		}
		if len(out) > most {
			err = fmt.Errorf("at most %d %s", most, name)
		}
		return out
	}
	s.Titles = list("job titles", s.Titles, 5) // each title is one request to a job board
	s.Skills = list("skills", s.Skills, 40)
	s.Excluded = list("excluded words", s.Excluded, 40)
	s.EmploymentTypes = list("employment types", s.EmploymentTypes, 4)
	s.WorkModes = list("work modes", s.WorkModes, 3)
	s.Location = strings.Join(strings.Fields(s.Location), " ")
	switch {
	case err != nil:
		return err
	case utf8.RuneCountInString(s.Location) > 80:
		return fmt.Errorf("the location is too long")
	case s.RadiusMiles < 0 || s.RadiusMiles > 200:
		return fmt.Errorf("the distance must be 0 to 200 miles")
	case s.PostedWithin < 1 || s.PostedWithin > 60:
		return fmt.Errorf("choose 1 to 60 days for the age of a posting")
	case s.MinSalary < 0 || s.MinSalary > 10_000_000 || s.MinDayRate < 0 || s.MinDayRate > 100_000 || s.MinMonths < 0 || s.MinMonths > 120:
		return fmt.Errorf("the lowest pay or contract length is out of range")
	}
	for _, v := range s.EmploymentTypes {
		if !slices.Contains(employmentTypes, v) {
			return fmt.Errorf("unknown employment type")
		}
	}
	for _, v := range s.WorkModes {
		if !slices.Contains(workModes, v) {
			return fmt.Errorf("unknown work mode")
		}
	}
	return nil
}

// Posting is one job, in the same form whatever board it came from. All of it is text of strangers.
type Posting struct {
	Source         string     `json:"source"` // reed or import
	ExternalID     string     `json:"external_id"`
	Title          string     `json:"title"`
	Company        string     `json:"company"`
	Location       string     `json:"location"`
	URL            string     `json:"url,omitempty"`
	EmploymentType string     `json:"employment_type,omitempty"`
	WorkMode       string     `json:"work_mode,omitempty"`
	SalaryMin      int        `json:"salary_min,omitempty"`
	SalaryMax      int        `json:"salary_max,omitempty"`
	DayRateMin     int        `json:"day_rate_min,omitempty"`
	DayRateMax     int        `json:"day_rate_max,omitempty"`
	Months         int        `json:"contract_months,omitempty"`
	Posted         *time.Time `json:"posted,omitempty"`
	Description    string     `json:"description,omitempty"`
}

func (p Posting) paid() bool { return p.SalaryMin+p.SalaryMax+p.DayRateMin+p.DayRateMax > 0 }

// Why a posting was left out. The page and the report count them.
const (
	OutExcluded = "excluded word"
	OutStale    = "too old"
	OutTitle    = "another job title"
	OutType     = "another employment type"
	OutMode     = "another work mode"
	OutDayRate  = "day rate too low"
	OutMonths   = "contract too short"
	OutSalary   = "salary too low"
)

// Reject says why a posting does not fit, or nothing. What a posting does not state never rules it out.
func (s Search) Reject(p Posting, now time.Time) string {
	text := strings.ToLower(p.Title + "\n" + p.Company + "\n" + p.Location + "\n" + p.Description)
	for _, word := range s.Excluded {
		if containsTerm(text, strings.ToLower(word)) {
			return OutExcluded
		}
	}
	if p.Posted != nil && now.Sub(*p.Posted) > time.Duration(s.PostedWithin+1)*24*time.Hour { // boards give a day without a time
		return OutStale
	}
	if len(s.Titles) > 0 && !s.titleFits(p.Title) && !slices.ContainsFunc(s.Titles, func(t string) bool { return containsTerm(text, strings.ToLower(t)) }) {
		return OutTitle
	}
	if len(s.EmploymentTypes) > 0 && p.EmploymentType != "" && !slices.Contains(s.EmploymentTypes, p.EmploymentType) {
		return OutType
	}
	if len(s.WorkModes) > 0 && p.WorkMode != "" && !slices.Contains(s.WorkModes, p.WorkMode) {
		return OutMode
	}
	if s.MinDayRate > 0 && p.DayRateMax > 0 && p.DayRateMax < s.MinDayRate {
		return OutDayRate
	}
	if s.MinMonths > 0 && p.Months > 0 && p.Months < s.MinMonths {
		return OutMonths
	}
	if s.MinSalary > 0 && p.SalaryMax > 0 && p.SalaryMax < s.MinSalary {
		return OutSalary
	}
	return ""
}

// titleFits reports whether all words of a wanted title are in the title, in any order.
func (s Search) titleFits(title string) bool {
	title = strings.ToLower(title)
	return slices.ContainsFunc(s.Titles, func(wanted string) bool {
		words := strings.Fields(strings.ToLower(wanted))
		return len(words) > 0 && !slices.ContainsFunc(words, func(w string) bool { return !containsTerm(title, w) })
	})
}

// Match is a posting that fits, with a score that anyone can follow. No model takes part in it.
type Match struct {
	Score       int      `json:"score"` // 0 to 100
	Recommended bool     `json:"recommended"`
	Reasons     []string `json:"reasons"`
	Risks       []string `json:"risks"`
}

const recommendFrom = 55

// Score rates a posting: up to 80 for what it has in common with the CV and the skills, 15 for the title, 5 for
// showing its pay. Without a CV and skills there is nothing to compare, so the first part is 50.
func (s Search) Score(p Posting, cv map[string]bool) Match {
	m := Match{Reasons: []string{}, Risks: []string{}, Score: 50}
	text := strings.ToLower(p.Title + "\n" + p.Description)
	var skills []string
	for _, skill := range s.Skills {
		if containsTerm(text, strings.ToLower(skill)) {
			skills = append(skills, skill)
		}
	}
	if len(cv) > 0 || len(s.Skills) > 0 {
		words := Keywords(p.Title + "\n" + p.Description)
		common := 0
		for word := range words {
			if cv[word] {
				common++
			}
		}
		// A long description must not lose against a short one, so at most 30 words are expected to match.
		share := func(part, whole, most int) int { return min(80, part*80/max(1, min(whole, most))) }
		m.Score = 0
		if len(cv) > 0 {
			m.Score = share(common, len(words), 30)
		}
		if len(s.Skills) > 0 {
			m.Score = max(m.Score, share(len(skills), len(s.Skills), 6))
		}
		if len(skills) > 0 {
			m.Reasons = append(m.Reasons, "Skills: "+strings.Join(skills[:min(len(skills), 8)], ", "))
		}
		if common >= 8 {
			m.Reasons = append(m.Reasons, fmt.Sprintf("%d words in common with your CV", common))
		}
	}
	if s.titleFits(p.Title) {
		m.Score += 15
		m.Reasons = append(m.Reasons, "The title fits")
	}
	if p.paid() {
		m.Score += 5
		m.Reasons = append(m.Reasons, "The pay is shown")
	} else {
		m.Risks = append(m.Risks, "The pay is not shown")
	}
	if p.WorkMode == "" {
		m.Risks = append(m.Risks, "The work mode is not stated")
	}
	if p.EmploymentType == "" && len(s.EmploymentTypes) > 0 {
		m.Risks = append(m.Risks, "The employment type is not stated")
	}
	m.Recommended = m.Score >= recommendFrom && len(m.Reasons) > 0
	return m
}

var commonWords = func() map[string]bool {
	out := map[string]bool{}
	for w := range strings.FieldsSeq(`that this will have from your with they been also into which their more role work team teams skills
		experience working including required ability knowledge strong excellent good great looking seeking candidate applicant must should
		would about years year company business join within across other such help support using used well time based over what when where
		there these those than then them some very only each both many make able like need just being were please apply opportunity salary benefits`) {
		out[w] = true
	}
	return out
}()

// Keywords returns the words of a text that say something about a job.
func Keywords(text string) map[string]bool {
	out := map[string]bool{}
	for word := range strings.FieldsFuncSeq(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '+' && r != '#'
	}) {
		if utf8.RuneCountInString(word) > 3 && !commonWords[word] {
			out[word] = true
		}
	}
	return out
}
