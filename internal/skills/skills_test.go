package skills

import "testing"

func TestMatch(t *testing.T) {
	for in, want := range map[string]string{
		"/code-review func main() {}": "code-review",
		"  /Code-Review\nfunc x()":    "code-review",
		"/summarize":                  "summarize",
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
