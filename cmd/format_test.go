package cmd

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestParseOutputFormat(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  string
	}{
		{"", "table"},
		{"table", "table"},
		{" JSON ", "json"},
	} {
		got, err := parseOutputFormat(tc.value, "table", "json")
		if err != nil || got != tc.want {
			t.Errorf("parseOutputFormat(%q) = %q, %v; want %q", tc.value, got, err, tc.want)
		}
	}

	_, err := parseOutputFormat("xml", "table", "json")
	if err == nil || !strings.Contains(err.Error(), `unsupported --format "xml"`) || !strings.Contains(err.Error(), "table, json") {
		t.Fatalf("parseOutputFormat(xml) error = %v, want the supported formats listed", err)
	}
}

// bin export output is committed to repositories, so its layout is a contract.
func TestWriteJSONIndentsWithFourSpaces(t *testing.T) {
	var out strings.Builder
	if err := writeJSON(&out, []map[string]string{{"path": "/bin/tool"}}); err != nil {
		t.Fatal(err)
	}
	if want := "[\n    {\n        \"path\": \"/bin/tool\"\n    }\n]\n"; out.String() != want {
		t.Fatalf("writeJSON() = %q, want %q", out.String(), want)
	}
}

func TestFormatFlagRejectsUnknownValue(t *testing.T) {
	for name, newCmd := range map[string]func() *cobra.Command{
		"export":   func() *cobra.Command { return newExportCmd().cmd },
		"list":     func() *cobra.Command { return newListCmd().cmd },
		"outdated": func() *cobra.Command { return newOutdatedCmd().cmd },
	} {
		t.Run(name, func(t *testing.T) {
			setupTestConfig(t)
			cmd := newCmd()
			cmd.SetArgs([]string{"--format=xml"})
			if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), `unsupported --format "xml"`) {
				t.Fatalf("error = %v, want the unsupported format rejected", err)
			}
		})
	}
}
