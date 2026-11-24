package providers

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// fakeGoTool replaces the go tool with a helper process. It knows the given
// module roots: `go list -m -json <module>@<version>` succeeds only for them,
// and `go install` writes a binary into GOBIN unless failInstall is set. Every
// invocation is appended to the returned log file, one line per call.
func fakeGoTool(t *testing.T, modules []string, failInstall bool) (callLog string) {
	t.Helper()
	previous := goInstallCommand
	t.Cleanup(func() { goInstallCommand = previous })

	callLog = filepath.Join(t.TempDir(), "calls")
	t.Setenv("GO_FAKE_MODULES", strings.Join(modules, ","))
	t.Setenv("GO_FAKE_CALLS", callLog)
	if failInstall {
		t.Setenv("GO_FAKE_INSTALL_FAIL", "1")
	}
	goInstallCommand = func(_ string, args ...string) *exec.Cmd {
		command := exec.Command(os.Args[0], append([]string{"-test.run=TestGoInstallHelperProcess", "--"}, args...)...)
		command.Env = append(os.Environ(), "GO_WANT_GO_INSTALL_HELPER=1")
		return command
	}
	return callLog
}

func goCalls(t *testing.T, callLog string) []string {
	t.Helper()
	content, err := os.ReadFile(callLog)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(content)), "\n")
}

// TestGoInstallHelperProcess is the fake go tool; it does nothing in a normal test run.
func TestGoInstallHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_GO_INSTALL_HELPER") != "1" {
		return
	}
	args := os.Args
	for i, arg := range args {
		if arg == "--" {
			args = args[i+1:]
			break
		}
	}

	if calls := os.Getenv("GO_FAKE_CALLS"); calls != "" {
		log, err := os.OpenFile(calls, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			os.Exit(4)
		}
		fmt.Fprintln(log, strings.Join(args, " "))
		log.Close()
	}

	switch args[0] {
	case "list":
		module, version, _ := strings.Cut(args[len(args)-1], "@")
		known := false
		for _, root := range strings.Split(os.Getenv("GO_FAKE_MODULES"), ",") {
			known = known || root == module
		}
		if !known {
			fmt.Fprintf(os.Stderr, "go: module %s: not a module root\n", module)
			os.Exit(1)
		}
		if version == "latest" {
			version = "v1.2.3"
		}
		fmt.Printf(`{"Path":%q,"Version":%q,"Time":"2024-01-01T00:00:00Z"}`, module, version)
		os.Exit(0)
	case "install":
		if os.Getenv("GO_FAKE_INSTALL_FAIL") == "1" {
			os.Exit(1)
		}
		outputDir := os.Getenv("GOBIN")
		if err := os.WriteFile(filepath.Join(outputDir, goInstallOutputName("tool", runtime.GOOS)), []byte("built"), 0o755); err != nil {
			os.Exit(2)
		}
		if capture := os.Getenv("GO_INSTALL_CAPTURE"); capture != "" {
			if err := os.WriteFile(capture, []byte(outputDir), 0o600); err != nil {
				os.Exit(3)
			}
		}
		os.Exit(0)
	}
	os.Exit(5)
}

func newTestGoInstall(t *testing.T, target string) *goinstall {
	t.Helper()
	p, err := newGoInstall(strings.TrimPrefix(target, "goinstall://"))
	if err != nil {
		t.Fatal(err)
	}
	return p.(*goinstall)
}

func TestGoInstallBuildFailureLeavesNormalGOBINUntouched(t *testing.T) {
	normalBin := filepath.Join(t.TempDir(), "tool")
	if err := os.WriteFile(normalBin, []byte("existing"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOBIN", filepath.Dir(normalBin))
	fakeGoTool(t, []string{"example.test/tool"}, true)

	if _, err := newTestGoInstall(t, "example.test/tool@v1.0.0").Fetch(&FetchOpts{}); err == nil {
		t.Fatal("Fetch succeeded after failed build")
	}
	contents, err := os.ReadFile(normalBin)
	if err != nil || string(contents) != "existing" {
		t.Fatalf("normal GOBIN executable = %q, err=%v", contents, err)
	}
}

func TestGoInstallMetadataFailureCleansIsolatedOutput(t *testing.T) {
	// Only the module root resolves at @latest; the explicit-version lookup
	// after the install fails for a module the fake does not know.
	fakeGoTool(t, []string{"example.test/tool"}, false)
	capture := filepath.Join(t.TempDir(), "output-dir")
	t.Setenv("GO_INSTALL_CAPTURE", capture)

	g := newTestGoInstall(t, "example.test/tool@v1.0.0")
	g.latest = &goModule{Path: "example.test/tool", Version: "v1.2.3"}
	g.repo = "example.test/missing"
	if _, err := g.Fetch(&FetchOpts{}); err == nil {
		t.Fatal("Fetch succeeded after metadata failure")
	}

	outputDir, err := os.ReadFile(capture)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(string(outputDir)); !os.IsNotExist(err) {
		t.Fatalf("isolated output directory still exists: %v", err)
	}
}

func TestGoInstallOutputName(t *testing.T) {
	for _, test := range []struct{ name, goos, want string }{
		{name: "tool", goos: "windows", want: "tool.exe"},
		{name: "tool.exe", goos: "windows", want: "tool.exe"},
		{name: "tool", goos: "linux", want: "tool"},
	} {
		if got := goInstallOutputName(test.name, test.goos); got != test.want {
			t.Fatalf("goInstallOutputName(%q, %q) = %q, want %q", test.name, test.goos, got, test.want)
		}
	}
}

func TestGoInstallFetchCleansIsolatedOutputWhenFileCloses(t *testing.T) {
	fakeGoTool(t, []string{"example.test/tool"}, false)
	capture := filepath.Join(t.TempDir(), "output-dir")
	t.Setenv("GO_INSTALL_CAPTURE", capture)

	file, err := newTestGoInstall(t, "example.test/tool@v1.0.0").Fetch(&FetchOpts{})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	output, err := os.ReadFile(capture)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(string(output)); err != nil {
		t.Fatalf("isolated output directory missing while the file is open: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(string(output)); !os.IsNotExist(err) {
		t.Fatalf("isolated output directory still exists: %v", err)
	}
}

func TestGoInstallFetchResolvesBaseModuleAndInstallTarget(t *testing.T) {
	for _, test := range []struct {
		name        string
		target      string
		wantInstall string
		wantVersion string
		wantCalls   []string
	}{
		{
			name:        "module root latest",
			target:      "goinstall://example.test/acme/tool",
			wantInstall: "install example.test/acme/tool@v1.2.3",
			wantVersion: "v1.2.3",
			wantCalls:   []string{"list -m -json example.test/acme/tool@latest"},
		},
		{
			name:        "nested command explicit version",
			target:      "goinstall://example.test/acme/tool/cmd/tool@v1.2.3",
			wantInstall: "install example.test/acme/tool/cmd/tool@v1.2.3",
			wantVersion: "v1.2.3",
			wantCalls: []string{
				"list -m -json example.test/acme/tool/cmd/tool@latest",
				"list -m -json example.test/acme/tool/cmd@latest",
				"list -m -json example.test/acme/tool@latest",
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			callLog := fakeGoTool(t, []string{"example.test/acme/tool"}, false)

			file, err := newTestGoInstall(t, test.target).Fetch(&FetchOpts{})
			if err != nil {
				t.Fatalf("Fetch: %v", err)
			}
			if err := file.Close(); err != nil {
				t.Fatalf("close fetched file: %v", err)
			}
			if file.Version != test.wantVersion {
				t.Errorf("version = %q, want %q", file.Version, test.wantVersion)
			}
			if file.PublishedAt == nil {
				t.Error("published time missing")
			}

			calls := goCalls(t, callLog)
			for _, want := range append([]string{test.wantInstall}, test.wantCalls...) {
				if !slices.Contains(calls, want) {
					t.Errorf("go calls %q lack %q", calls, want)
				}
			}
		})
	}
}

func TestGoInstallResolvesSubPathToBaseModule(t *testing.T) {
	fakeGoTool(t, []string{"go.kenn.io/kata"}, false)
	g := newTestGoInstall(t, "goinstall://go.kenn.io/kata/cmd/kata@latest")

	release, err := g.GetLatestVersion()
	if err != nil {
		t.Fatalf("GetLatestVersion: %v", err)
	}
	if g.repo != "go.kenn.io/kata" || g.subPath != "/cmd/kata" {
		t.Errorf("repo, subPath = %q, %q; want go.kenn.io/kata, /cmd/kata", g.repo, g.subPath)
	}
	if release.Version != "v1.2.3" || release.URL != "go.kenn.io/kata" {
		t.Errorf("release = %+v", release)
	}
}

func TestGoInstallReportsUnresolvableModule(t *testing.T) {
	fakeGoTool(t, nil, false)
	_, err := newTestGoInstall(t, "goinstall://example.test/missing/cmd").GetLatestVersion()
	if err == nil || !strings.Contains(err.Error(), "not a module root") {
		t.Fatalf("error = %v, want go list diagnostics", err)
	}
}

func TestParseRepo(t *testing.T) {
	cases := []struct {
		url                         string
		wantRepo, wantTag, wantName string
	}{
		{url: "github.com/example/tool", wantRepo: "github.com/example/tool", wantName: "tool"},
		{url: "github.com/example/tool@latest", wantRepo: "github.com/example/tool", wantName: "tool"},
		{url: "github.com/example/tool@v1.2.3", wantRepo: "github.com/example/tool", wantTag: "v1.2.3", wantName: "tool"},
		{url: "github.com/example/tool/cmd/tool@v1.2.3", wantRepo: "github.com/example/tool/cmd/tool", wantTag: "v1.2.3", wantName: "tool"},
		{url: "tool@v1.2.3", wantRepo: "tool", wantTag: "v1.2.3", wantName: "tool"},
	}

	for _, c := range cases {
		t.Run(c.url, func(t *testing.T) {
			repo, tag, name := parseRepo(c.url)
			if repo != c.wantRepo || tag != c.wantTag || name != c.wantName {
				t.Errorf("parseRepo(%q) = %q, %q, %q; want %q, %q, %q", c.url, repo, tag, name, c.wantRepo, c.wantTag, c.wantName)
			}
		})
	}
}
