package cmd

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/aaronflorey/bin/pkg/assets"
	"github.com/aaronflorey/bin/pkg/binfs"
	"github.com/aaronflorey/bin/pkg/providers"
	"github.com/caarlos0/log"
	"github.com/moby/sys/atomicwriter"
	"github.com/spf13/cobra"
)

type runCmd struct {
	cmd          *cobra.Command
	opts         runOpts
	userCacheDir func() (string, error)
}

type runOpts struct {
	provider       string
	all            bool
	autoSelect     string
	nonInteractive bool
}

type runTarget struct {
	url  string
	args []string
}

func newRunCmd() *runCmd {
	root := &runCmd{userCacheDir: os.UserCacheDir}
	cmd := &cobra.Command{
		Use:           "run <url> [-- args...]",
		Short:         "Downloads a binary into cache and runs it",
		Long:          "Downloads the resolved executable into the user cache and runs it without adding it to config.json. Cached binaries are stored under os.UserCacheDir()/bin (for example ~/.cache/bin on Linux). Remove individual cached files or clear that directory manually to clean up.",
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			target, err := parseRunTarget(args, cmd.ArgsLenAtDash())
			if err != nil {
				return err
			}

			resolved := resolveFetchRequest(target.url, root.opts.provider, providers.FetchOpts{
				All:            root.opts.all,
				AutoSelect:     root.opts.autoSelect,
				NonInteractive: root.opts.nonInteractive,
			})

			userCacheDir, err := root.userCacheDir()
			if err != nil {
				return err
			}
			cache, err := loadRunCache(filepath.Join(userCacheDir, "bin"))
			if err != nil {
				return err
			}

			cachedPath, err := root.cachedBinary(cache, resolved)
			if err != nil {
				return err
			}
			if cachedPath == "" {
				cachedPath, err = root.fetchIntoCache(cache, resolved)
				if err != nil {
					return err
				}
			}
			if err := cache.save(); err != nil {
				return err
			}

			return executeCachedBinary(cmd, cachedPath, target.args)
		},
	}

	root.cmd = cmd
	root.cmd.Flags().SetInterspersed(false)
	enableSpinner(root.cmd)
	root.cmd.Flags().BoolVarP(&root.opts.all, "all", "a", false, "Show all possible download options (skip scoring & filtering)")
	root.cmd.Flags().StringVarP(&root.opts.provider, "provider", "p", "", "Forces to use a specific provider")
	root.cmd.Flags().StringVarP(&root.opts.autoSelect, "select", "s", "", "Auto select installation file (skips interactive prompt)")
	root.cmd.Flags().BoolVar(&root.opts.nonInteractive, "non-interactive", false, "Disable prompts and fail on ambiguous choices")
	return root
}

func parseRunTarget(args []string, argsLenAtDash int) (*runTarget, error) {
	urlArgs := args
	passthroughArgs := []string{}
	if argsLenAtDash >= 0 {
		urlArgs = args[:argsLenAtDash]
		passthroughArgs = args[argsLenAtDash:]
	} else if len(args) >= 1 {
		urlArgs = args[:1]
		passthroughArgs = args[1:]
	}
	if len(passthroughArgs) > 0 && passthroughArgs[0] == "--" {
		passthroughArgs = passthroughArgs[1:]
	}

	if len(urlArgs) != 1 {
		return nil, fmt.Errorf("expected exactly one run target URL")
	}

	return &runTarget{url: urlArgs[0], args: passthroughArgs}, nil
}

// cachedBinary returns the cached executable for the release a run would
// fetch, or "" when it must be fetched.
func (root *runCmd) cachedBinary(cache *runCache, resolved *resolvedFetchRequest) (string, error) {
	version, err := root.runVersion(resolved)
	if err != nil || version == "" {
		return "", err
	}

	path, ok := cache.lookup(resolved.url, version)
	if !ok {
		return "", nil
	}
	if err := cache.pruneOthers(resolved.url, version, path); err != nil {
		return "", err
	}
	log.Infof("Reusing cached binary %s", path)
	return path, nil
}

// runVersion is the release version a run will use: the requested one, or the
// provider's latest. It is "" when the provider names no release.
func (root *runCmd) runVersion(resolved *resolvedFetchRequest) (string, error) {
	if version := resolved.fetchOpts.Version; version != "" {
		return version, nil
	}

	p, err := newProvider(resolved.url, root.opts.provider)
	if err != nil {
		return "", err
	}
	release, err := p.GetLatestVersion()
	if err != nil || release == nil {
		return "", err
	}
	return release.Version, nil
}

// fetchIntoCache downloads the release, stores it in the cache and records it,
// dropping cached versions it supersedes.
func (root *runCmd) fetchIntoCache(cache *runCache, resolved *resolvedFetchRequest) (string, error) {
	_, file, err := fetchBinary(resolved.url, root.opts.provider, resolved.fetchOpts, false)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()

	cachePath, err := cache.pathFor(file.Name, file.Version)
	if err != nil {
		return "", err
	}
	if err := ensureCachedBinary(file, cachePath); err != nil {
		return "", err
	}

	if file.Version != "" {
		cache.record(resolved.url, file.Version, cachePath)
		if err := cache.pruneOthers(resolved.url, file.Version, cachePath); err != nil {
			return "", err
		}
	}
	return cachePath, nil
}

func ensureCachedBinary(file *providers.File, cachePath string) error {
	if info, err := os.Stat(cachePath); err == nil {
		if info.IsDir() {
			return fmt.Errorf("cache path %s is a directory", cachePath)
		}
		log.Infof("Reusing cached binary %s", cachePath)
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(cachePath), 0o755); err != nil {
		return err
	}

	fs := binfs.New(false)
	staged, err := prepareStagedBinary(file, cachePath, fs)
	if err != nil {
		return fmt.Errorf("error caching binary: %w", err)
	}
	defer staged.Discard()
	if err := fs.Publish(staged.Path, cachePath); err != nil {
		return fmt.Errorf("error caching binary: %w", err)
	}
	return nil
}

// runCache indexes the executables `bin run` has downloaded by source URL and
// release version. It is loaded once per run, changed in memory, and saved
// once. On disk the index is flat, mapping "url|version" to the path.
type runCache struct {
	dir   string
	index map[string]map[string]string // url -> version -> executable path
	dirty bool
}

func (c *runCache) indexPath() string {
	return filepath.Join(c.dir, "run-index.json")
}

func loadRunCache(dir string) (*runCache, error) {
	cache := &runCache{dir: dir, index: map[string]map[string]string{}}
	raw, err := os.ReadFile(cache.indexPath())
	if errors.Is(err, os.ErrNotExist) || (err == nil && len(raw) == 0) {
		return cache, nil
	}
	if err != nil {
		return nil, err
	}

	var flat map[string]string
	if err := json.Unmarshal(raw, &flat); err != nil {
		return nil, err
	}
	for key, path := range flat {
		// Versions are release tags; a URL is the part that may contain "|".
		if i := strings.LastIndex(key, "|"); i >= 0 {
			cache.put(key[:i], key[i+1:], path)
		}
	}
	return cache, nil
}

func (c *runCache) save() error {
	if !c.dirty {
		return nil
	}
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		return err
	}

	flat := map[string]string{}
	for url, versions := range c.index {
		for version, path := range versions {
			flat[url+"|"+version] = path
		}
	}
	raw, err := json.MarshalIndent(flat, "", "    ")
	if err != nil {
		return err
	}
	return atomicwriter.WriteFile(c.indexPath(), raw, 0o644)
}

// pathFor is where the executable of one release is stored. The version is
// part of the filename, encoded when it is not a portable name.
func (c *runCache) pathFor(name, version string) (string, error) {
	if err := binfs.ValidatePortableName(name); err != nil {
		return "", fmt.Errorf("invalid fetched binary name: %w", err)
	}

	fileName := assets.SanitizeName(name, version)
	if version != "" {
		fileName = fmt.Sprintf("%s-%s", fileName, runCacheVersionComponent(version))
	}
	if err := binfs.ValidatePortableName(fileName); err != nil {
		return "", fmt.Errorf("invalid cache filename: %w", err)
	}

	return filepath.Join(c.dir, fileName), nil
}

func runCacheVersionComponent(version string) string {
	if binfs.ValidatePortableName(version) == nil {
		if strings.HasPrefix(version, "~") {
			return "~" + version
		}
		return version
	}

	return "~" + base64.RawURLEncoding.EncodeToString([]byte(version))
}

// lookup returns the cached executable of a release. An entry whose file is
// gone is dropped.
func (c *runCache) lookup(url, version string) (string, bool) {
	path, ok := c.index[url][version]
	if !ok {
		return "", false
	}

	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		return path, true
	}

	c.forget(url, version)
	return "", false
}

func (c *runCache) put(url, version, path string) {
	if c.index[url] == nil {
		c.index[url] = map[string]string{}
	}
	c.index[url][version] = path
}

func (c *runCache) record(url, version, path string) {
	c.put(url, version, path)
	c.dirty = true
}

func (c *runCache) forget(url, version string) {
	delete(c.index[url], version)
	if len(c.index[url]) == 0 {
		delete(c.index, url)
	}
	c.dirty = true
}

// pruneOthers drops every other cached version of url and deletes their files
// unless another entry still uses them.
func (c *runCache) pruneOthers(url, keepVersion, keepPath string) error {
	stale := maps.Clone(c.index[url])
	delete(stale, keepVersion)
	if len(stale) == 0 {
		return nil
	}

	for version := range stale {
		c.forget(url, version)
	}

	inUse := map[string]struct{}{keepPath: {}}
	for _, versions := range c.index {
		for _, path := range versions {
			inUse[path] = struct{}{}
		}
	}
	for _, path := range stale {
		if _, used := inUse[path]; path == "" || used {
			continue
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

var execCommand = exec.Command

func executeCachedBinary(cmd *cobra.Command, path string, args []string) error {
	if err := assets.ValidateRunnablePayload(path, filepath.Base(path)); err != nil {
		return fmt.Errorf("cached binary %s is unsafe; remove it and retry: %w", path, err)
	}
	child := execCommand(path, args...)
	child.Stdin = cmd.InOrStdin()
	child.Stdout = cmd.OutOrStdout()
	child.Stderr = cmd.ErrOrStderr()

	if err := child.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return wrapErrorWithCode(err, exitErr.ExitCode())
		}
		return err
	}

	return nil
}
