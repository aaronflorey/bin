package digest

import (
	"strings"
	"testing"
)

func TestMatches(t *testing.T) {
	sum := Bytes([]byte("payload"))
	for name, test := range map[string]struct {
		actual, expected string
		want             bool
	}{
		"equal":            {sum, sum, true},
		"case insensitive": {sum, strings.ToUpper(sum), true},
		"different":        {sum, Bytes([]byte("other")), false},
		"empty expected":   {sum, "", false},
		"both empty":       {"", "", false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := Matches(test.actual, test.expected); got != test.want {
				t.Fatalf("Matches(%q, %q) = %v, want %v", test.actual, test.expected, got, test.want)
			}
		})
	}
}
