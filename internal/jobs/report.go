package jobs

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
)

// SourceStatus says what became of one source in a run.
type SourceStatus struct {
	Source string `json:"source"`
	Status string `json:"status"` // ok, off or failed
	Found  int    `json:"found"`
	Note   string `json:"note,omitempty"`
}

// Result is a posting that fitted in a run.
type Result struct {
	ListingID string  `json:"id"`
	State     string  `json:"state"` // new, saved, applied or hidden
	New       bool    `json:"is_new"`
	Posting   Posting `json:"posting"`
	Match
}

// Pay describes what a posting says about money.
func (p Posting) Pay() string {
	span := func(low, high int, per string) string {
		switch {
		case low > 0 && high > low:
			return fmt.Sprintf("£%s to £%s %s", thousands(low), thousands(high), per)
		case max(low, high) > 0:
			return fmt.Sprintf("£%s %s", thousands(max(low, high)), per)
		}
		return ""
	}
	return cmp.Or(span(p.SalaryMin, p.SalaryMax, "a year"), span(p.DayRateMin, p.DayRateMax, "a day"))
}

func thousands(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

var markdownSigns = strings.NewReplacer(`\`, `\\`, "`", "\\`", "*", `\*`, "_", `\_`, "[", `\[`, "]", `\]`, "<", `\<`, ">", `\>`, "#", `\#`, "|", `\|`, "!", `\!`)

func (p Posting) facts() []string {
	return slices.DeleteFunc([]string{p.Location, p.Pay(), p.WorkMode, p.EmploymentType}, func(s string) bool { return s == "" })
}

// Report writes a run as Markdown. Texts of a posting cannot add links or headings to it.
func Report(started time.Time, sources []SourceStatus, results []Result, rejected map[string]int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Job search, %s\n\n## Sources\n\n", started.Format("2 January 2006 15:04 MST"))
	for _, s := range sources {
		name := map[string]string{"reed": "Reed", "import": "Imported jobs"}[s.Source]
		fmt.Fprintf(&b, "- **%s**: %s, %d found", name, s.Status, s.Found)
		if s.Note != "" {
			b.WriteString(". " + markdownSigns.Replace(s.Note))
		}
		b.WriteString("\n")
	}
	good := 0
	for _, r := range results {
		if r.Recommended {
			good++
		}
	}
	fits := "jobs fit"
	if len(results) == 1 {
		fits = "job fits"
	}
	fmt.Fprintf(&b, "\n## %d %s, %d recommended\n", len(results), fits, good)
	for _, r := range results {
		title := markdownSigns.Replace(r.Posting.Title)
		if r.Posting.URL != "" {
			title = "[" + title + "](<" + strings.NewReplacer("<", "%3C", ">", "%3E", " ", "%20").Replace(r.Posting.URL) + ">)"
		}
		fmt.Fprintf(&b, "\n### %s, %s\n\n**%d of 100**%s\n\n", title, markdownSigns.Replace(r.Posting.Company), r.Score, map[bool]string{true: ", recommended"}[r.Recommended])
		if facts := r.Posting.facts(); len(facts) > 0 {
			b.WriteString("- " + markdownSigns.Replace(strings.Join(facts, ", ")) + "\n")
		}
		if len(r.Reasons) > 0 {
			b.WriteString("- For it: " + markdownSigns.Replace(strings.Join(r.Reasons, "; ")) + "\n")
		}
		if len(r.Risks) > 0 {
			b.WriteString("- To check: " + markdownSigns.Replace(strings.Join(r.Risks, "; ")) + "\n")
		}
	}
	if len(rejected) > 0 {
		b.WriteString("\n## Left out\n\n")
		reasons := make([]string, 0, len(rejected))
		for reason := range rejected {
			reasons = append(reasons, reason)
		}
		slices.SortFunc(reasons, func(a, b string) int { return cmp.Or(cmp.Compare(rejected[b], rejected[a]), cmp.Compare(a, b)) })
		for _, reason := range reasons {
			fmt.Fprintf(&b, "- %s: %d\n", reason, rejected[reason])
		}
	}
	return b.String()
}

// Digest is the short plain text about the new recommended jobs, for a note and a mail.
func Digest(results []Result, most int) string {
	var b strings.Builder
	n := 0
	for _, r := range results {
		if !r.New || !r.Recommended || r.State == "hidden" {
			continue
		}
		if n++; n > most {
			continue
		}
		fmt.Fprintf(&b, "%d. %s, %s", n, r.Posting.Title, r.Posting.Company)
		if facts := r.Posting.facts(); len(facts) > 0 {
			b.WriteString(" (" + strings.Join(facts, ", ") + ")")
		}
		b.WriteString("\n")
	}
	if n > most {
		fmt.Fprintf(&b, "And %d more.\n", n-most)
	}
	return strings.TrimSpace(b.String())
}

// Sort puts the best first, then what is new, then the newest.
func Sort(results []Result) {
	posted := func(r Result) int64 {
		if r.Posting.Posted == nil {
			return 0
		}
		return r.Posting.Posted.Unix()
	}
	slices.SortStableFunc(results, func(a, b Result) int {
		if a.Score == b.Score && a.New != b.New {
			if a.New {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(posted(b), posted(a)))
	})
}
