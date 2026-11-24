package binfs

import "testing"

func TestValidatePortableName(t *testing.T) {
	for _, name := range []string{"tool", "tool.exe", "$REMOTE", "name.with.dots", "COM0", "com10", "console", "lpt"} {
		if err := ValidatePortableName(name); err != nil {
			t.Errorf("ValidatePortableName(%q) error = %v", name, err)
		}
	}

	for _, name := range []string{"", ".", "..", "...", ".......", "tool/child", `tool\child`, "/tool", `C:tool`, `\\server\share`, "NUL", "nul", "aux.txt", "Con.tar.gz", "COM1", "lpt9.log", "tool?", "tool*", `tool"x`, "tool|x", "tool<x", "tool>x", "tool.", "tool ", "tool\x00name", "tool:name"} {
		if err := ValidatePortableName(name); err == nil {
			t.Errorf("ValidatePortableName(%q) succeeded", name)
		}
	}
}
