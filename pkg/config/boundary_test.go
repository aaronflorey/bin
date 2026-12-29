package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadExistingReadsWithoutCreatingConfig(t *testing.T) {
	t.Cleanup(func() { cfg = config{} })
	configPath := filepath.Join(t.TempDir(), "sub", "config.json")
	t.Setenv("BIN_CONFIG", configPath)

	cfg = config{}
	if err := LoadExisting(); err != nil {
		t.Fatalf("LoadExisting without a config file: %v", err)
	}
	if !cfg.UseGHAuth {
		t.Fatal("absent config did not default use_gh_for_github_token to true")
	}
	if _, err := os.Stat(filepath.Dir(configPath)); !os.IsNotExist(err) {
		t.Fatalf("LoadExisting created config state: %v", err)
	}

	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		t.Fatal(err)
	}
	const stored = `{"use_gh_for_github_token": false}`
	if err := os.WriteFile(configPath, []byte(stored), configFileMode); err != nil {
		t.Fatal(err)
	}
	if err := LoadExisting(); err != nil {
		t.Fatalf("LoadExisting: %v", err)
	}
	if cfg.UseGHAuth {
		t.Fatal("explicit use_gh_for_github_token=false was ignored")
	}
	if raw, _ := os.ReadFile(configPath); string(raw) != stored {
		t.Fatalf("LoadExisting rewrote the config: %s", raw)
	}
}

func TestLoadDropsNullRecords(t *testing.T) {
	t.Cleanup(func() { cfg = config{} })
	configPath := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("BIN_CONFIG", configPath)
	defaultPath, _ := json.Marshal(t.TempDir())
	raw := `{"default_path": ` + string(defaultPath) + `, "bins": {"/x/gone": null, "/x/kept": {"path": "/x/kept"}}}`
	if err := os.WriteFile(configPath, []byte(raw), configFileMode); err != nil {
		t.Fatal(err)
	}

	if err := CheckAndLoad(nil); err != nil {
		t.Fatalf("CheckAndLoad: %v", err)
	}
	if _, ok := cfg.Bins["/x/gone"]; ok || cfg.Bins["/x/kept"] == nil {
		t.Fatalf("bins after load = %#v", cfg.Bins)
	}
}

func TestLoadRejectsUnparsableDefaultChmod(t *testing.T) {
	t.Cleanup(func() { cfg = config{} })
	configPath := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("BIN_CONFIG", configPath)
	for _, value := range []string{"rwxr-xr-x", "0789", "-1"} {
		raw := `{"default_chmod": "` + value + `"}`
		if err := os.WriteFile(configPath, []byte(raw), configFileMode); err != nil {
			t.Fatal(err)
		}
		if err := CheckAndLoad(nil); err == nil || !strings.Contains(err.Error(), "default_chmod") {
			t.Errorf("CheckAndLoad with default_chmod %q = %v, want a default_chmod error", value, err)
		}
	}
}

func TestBinaryExpandedPathExpandsDirectoryOnly(t *testing.T) {
	t.Setenv("BIN_TEST_DIR", "/opt/tools")
	b := &Binary{Path: "$BIN_TEST_DIR/bin/$BIN_TEST_NAME"}
	if got, want := b.ExpandedPath(), filepath.Join("/opt/tools", "bin", "$BIN_TEST_NAME"); got != want {
		t.Fatalf("ExpandedPath = %q, want %q", got, want)
	}
}

func TestBinaryIsSystemPackage(t *testing.T) {
	for mode, want := range map[string]bool{"": false, InstallModeBinary: false, InstallModeSystemPackage: true} {
		if got := (&Binary{InstallMode: mode}).IsSystemPackage(); got != want {
			t.Errorf("IsSystemPackage with mode %q = %v, want %v", mode, got, want)
		}
	}
}

func TestLoadBinsKeyIsPath(t *testing.T) {
	data := []byte(`{"bins": {"/x/tool": {}, "/x/other": {"path": "/x/other"}}}`)
	loaded, err := decodeConfig(data)
	if err != nil {
		t.Fatalf("decodeConfig: %v", err)
	}
	if got := loaded.Bins["/x/tool"].Path; got != "/x/tool" {
		t.Fatalf("record without a path = %q, want its key", got)
	}

	_, err = decodeConfig([]byte(`{"bins": {"/x/other": {"path": "/x/tool"}}}`))
	if err == nil || !strings.Contains(err.Error(), `"/x/other"`) || !strings.Contains(err.Error(), `"/x/tool"`) {
		t.Fatalf("decodeConfig with a mismatched key = %v, want an error naming both", err)
	}
}

func TestLoadExistingFailureLeavesDefaults(t *testing.T) {
	t.Cleanup(func() { cfg = config{} })
	configPath := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("BIN_CONFIG", configPath)
	if err := os.WriteFile(configPath, []byte("{not json"), configFileMode); err != nil {
		t.Fatal(err)
	}

	cfg = config{}
	if err := LoadExisting(); err == nil {
		t.Fatal("LoadExisting accepted invalid JSON")
	}
	if !cfg.UseGHAuth || cfg.Bins == nil {
		t.Fatalf("config after a failed load = %#v, want defaults", cfg)
	}
}

func TestDefaultMode(t *testing.T) {
	if mode, ok := (&config{DefaultChmod: "0750"}).DefaultMode(); !ok || mode != 0o750 {
		t.Fatalf("DefaultMode(0750) = %v, %v", mode, ok)
	}
	if _, ok := (&config{}).DefaultMode(); ok {
		t.Fatal("DefaultMode with no default_chmod reported a mode")
	}
}
