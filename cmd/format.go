package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
)

// parseOutputFormat normalises a --format value. Matching ignores case and
// surrounding space, and an empty value selects formats[0].
func parseOutputFormat(value string, formats ...string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(value))
	if normalized == "" {
		return formats[0], nil
	}
	if !slices.Contains(formats, normalized) {
		return "", fmt.Errorf("unsupported --format %q: expected one of %s", value, strings.Join(formats, ", "))
	}
	return normalized, nil
}

func writeJSON(w io.Writer, value any) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "    ")
	return encoder.Encode(value)
}
