package voice

import (
	"slices"
	"testing"
)

func TestExtractCompleteSentences(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want []string
		tail string
	}{
		{"Hello. World", []string{"Hello."}, " World"},
		{"Pi is 3.", nil, "Pi is 3."},
		{"Pi is 3.14 ok. Next", []string{"Pi is 3.14 ok."}, " Next"},
		{"line one\nline two", []string{"line one"}, "line two"},
		{"Done!", []string{"Done!"}, ""},
	} {
		if got, tail := ExtractCompleteSentences(tc.in); !slices.Equal(got, tc.want) || tail != tc.tail {
			t.Errorf("%q = %q, %q", tc.in, got, tail)
		}
	}
}
