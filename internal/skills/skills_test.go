package skills

import (
	"regexp"
	"strings"
	"testing"
)

func TestMatch(t *testing.T) {
	for in, want := range map[string]string{
		"/code-review func main() {}": "code-review",
		"  /Code-Review\nfunc x()":    "code-review",
		"/summarize":                  "summarize",
		"/architecture a shop":        "architecture",
		"/recall the port":            "recall",
		"/code-reviewer x":            "",
		"please /code-review":         "",
		"/":                           "",
		"/ plan":                      "",
		"/usr/bin/env":                "",
		"":                            "",
	} {
		got, ok := Match(in)
		if got.ID != want || ok != (want != "") {
			t.Errorf("Match(%q) = %q %v", in, got.ID, ok)
		}
		if ok && got.Guidance == "" {
			t.Errorf("%q has no guidance", in)
		}
	}
}

func TestCatalog(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range All() {
		if seen[s.ID] || !regexp.MustCompile(`^[a-z][a-z-]+$`).MatchString(s.ID) {
			t.Errorf("%q is used twice, or the pages cannot match it", s.ID)
		}
		seen[s.ID] = true
		if s.Name == "" || s.Hint == "" || s.Input == "" || strings.HasSuffix(s.Input, ".") || s.Code && s.Design {
			t.Errorf("%s is incomplete", s.ID)
		}
		got, _ := Match("/" + s.ID)
		// The guidance is sent again with every later turn of the chat, from a context of about 9 KB.
		if len(got.Guidance) > 1600 {
			t.Errorf("%s: %d bytes of guidance", s.ID, len(got.Guidance))
		}
		if strings.HasSuffix(got.Guidance, grounded) == s.Open {
			t.Errorf("%s: the rule to use only the given text does not match Open", s.ID)
		}
	}
	for _, id := range []string{"architecture", "diagram"} {
		if s, _ := Match("/" + id); !strings.Contains(s.Guidance, "```mermaid") || !s.Design {
			t.Errorf("%s does not lead to a diagram", id)
		}
	}
}
