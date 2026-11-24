package assets

import (
	"slices"
	"testing"
)

func TestSplitNameKeepsX8664WholeWherever(t *testing.T) {
	for name, want := range map[string][]string{
		"tool-1.0.0-1.x86_64.rpm":    {"tool", "1", "0", "0", "1", "x86_64", "rpm"},
		"tool_x86_64_linux":          {"tool", "x86_64", "linux"},
		"x86_64-tool":                {"x86_64", "tool"},
		"tool-linux.x86_64":          {"tool", "linux", "x86_64"},
		"tool-ax86_64":               {"tool", "ax86", "64"},
		"tool-x86_640":               {"tool", "x86_640"},
		"tool-linux-x86_64v3":        {"tool", "linux", "x86_64v3"},
		"tool+linux+amd64.tar.gz":    {"tool", "linux", "amd64", "tar", "gz"},
		"tool_linux_x86_64.tar.gz":   {"tool", "linux", "x86_64", "tar", "gz"},
		"tool-x86_64-unknown-linux":  {"tool", "x86_64", "unknown", "linux"},
		"tool-1.0.0.x86_64.tar.gz":   {"tool", "1", "0", "0", "x86_64", "tar", "gz"},
		"tool-ARM-linux_x86_64-musl": {"tool", "ARM", "linux", "x86_64", "musl"},
	} {
		if got, _ := splitName(name, nameDelimiters); !slices.Equal(got, want) {
			t.Errorf("splitName(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestNamedTargetFactsAcceptsPlusDelimitedNames(t *testing.T) {
	if got := namedTargetFacts("tool+linux+amd64", osTable); !slices.Equal(got, []string{"linux"}) {
		t.Fatalf("OS facts = %q", got)
	}
}
