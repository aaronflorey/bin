package providers

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/aaronflorey/bin/pkg/spinner"
	"github.com/caarlos0/log"
)

// goInstallCommand starts the go tool. Module lookups and installs both go
// through it, so they honour the user's GOPROXY, GOPRIVATE and GOFLAGS.
var goInstallCommand = exec.Command

type goinstall struct {
	name, repo, subPath string
	// tag is the version requested in the source; "" means the latest version.
	tag string
	// latest is the base module's latest version, known once the module is resolved.
	latest *goModule
}

// goModule is the subset of `go list -m -json` output that bin uses.
type goModule struct {
	Path    string
	Version string
	Time    time.Time
}

func parseRepo(repoPath string) (repo, tag, name string) {
	repo = repoPath
	if i := strings.LastIndex(repoPath, "@"); i > -1 {
		repo = path.Clean(repoPath[:i])
		tag = repoPath[i+1:]
	}
	if tag == "latest" {
		tag = ""
	}
	return repo, tag, path.Base(repo)
}

func newGoInstall(repo string) (Provider, error) {
	repo, tag, name := parseRepo(repo)
	return &goinstall{repo: repo, tag: tag, name: name}, nil
}

// listModule asks the go tool for the module version, which resolves it through
// the user's module proxy configuration.
func listModule(module, version string) (*goModule, error) {
	out, err := goInstallCommand("go", "list", "-m", "-json", module+"@"+version).Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
			return nil, fmt.Errorf("go list %s@%s: %w: %s", module, version, err, strings.TrimSpace(string(exitErr.Stderr)))
		}
		return nil, fmt.Errorf("go list %s@%s: %w", module, version, err)
	}

	var mod goModule
	if err := json.Unmarshal(out, &mod); err != nil {
		return nil, fmt.Errorf("decoding go list output for %s@%s: %w", module, version, err)
	}
	if mod.Version == "" {
		return nil, fmt.Errorf("go list %s@%s reported no version", module, version)
	}
	return &mod, nil
}

// resolveModule splits the install path into its module root and sub-path by
// finding the longest path prefix that is a module, and records that module's
// latest version. It runs at Fetch time rather than at construction so that
// building a provider never runs the go tool.
func (g *goinstall) resolveModule() error {
	if g.latest != nil {
		return nil
	}

	var firstErr error
	for importPath := g.repo; importPath != "." && importPath != "/"; importPath = path.Dir(importPath) {
		module, err := listModule(importPath, "latest")
		if err != nil {
			firstErr = cmp.Or(firstErr, err)
			continue
		}
		g.latest = module
		if module.Path != g.repo {
			g.subPath = strings.TrimPrefix(g.repo, module.Path)
			g.repo = module.Path
			log.Debugf("Using base module %s with sub path %q", g.repo, g.subPath)
		}
		return nil
	}
	return fmt.Errorf("no Go module found for %s: %w", g.repo, firstErr)
}

func (g *goinstall) Fetch(opts *FetchOpts) (*File, error) {
	if err := g.resolveModule(); err != nil {
		return nil, err
	}

	tag := cmp.Or(opts.Version, g.tag)
	module := g.latest
	if tag == "" {
		log.Infof("Getting latest release for %s", g.repo)
		tag = module.Version
	} else {
		log.Infof("Getting %s release for %s", tag, g.repo)
		module = nil
	}

	outputDir, err := os.MkdirTemp("", "bin-goinstall-*")
	if err != nil {
		return nil, fmt.Errorf("create isolated Go install directory: %w", err)
	}
	cleanupOutput := func() error { return os.RemoveAll(outputDir) }

	cmd := goInstallCommand("go", "install", fmt.Sprintf("%s%s@%s", g.repo, g.subPath, tag))
	cmd.Env = append(cmd.Environ(), "GOBIN="+outputDir)
	cmd.Stdout = spinner.Writer(os.Stdout)
	cmd.Stderr = spinner.Writer(os.Stderr)

	if err := cmd.Run(); err != nil {
		_ = cleanupOutput()
		return nil, fmt.Errorf("failed to install package: %w", err)
	}

	goBinPath := filepath.Join(outputDir, goInstallOutputName(g.name, runtime.GOOS))

	file, err := os.Open(goBinPath)
	if err != nil {
		_ = cleanupOutput()
		return nil, fmt.Errorf("failed to open path '%s': %w", goBinPath, err)
	}

	if module == nil {
		if module, err = listModule(g.repo, tag); err != nil {
			_ = file.Close()
			_ = cleanupOutput()
			return nil, err
		}
	}

	return &File{
		Data:        &cleanupOnClose{ReadCloser: file, cleanup: cleanupOutput},
		Name:        g.name,
		SourceAsset: g.name,
		Version:     tag,
		PublishedAt: &module.Time,
	}, nil
}

func goInstallOutputName(name, goos string) string {
	if goos == "windows" && filepath.Ext(name) != ".exe" {
		return name + ".exe"
	}
	return name
}

// cleanupOnClose runs cleanup once the wrapped stream is closed, reporting
// both close and cleanup failures.
type cleanupOnClose struct {
	io.ReadCloser
	cleanup func() error
}

func (c *cleanupOnClose) Close() error {
	return errors.Join(c.ReadCloser.Close(), c.cleanup())
}

func (g *goinstall) GetLatestVersion() (*ReleaseInfo, error) {
	if err := g.resolveModule(); err != nil {
		return nil, err
	}

	return &ReleaseInfo{
		Version:     g.latest.Version,
		URL:         g.repo,
		PublishedAt: &g.latest.Time,
	}, nil
}

func (g *goinstall) GetID() string {
	return idGoInstall
}
