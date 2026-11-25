package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aaronflorey/bin/pkg/assets"
	"github.com/aaronflorey/bin/pkg/binfs"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/digest"
	"github.com/aaronflorey/bin/pkg/prompt"
	"github.com/aaronflorey/bin/pkg/providers"
	"github.com/aaronflorey/bin/pkg/systempackage"
	"github.com/caarlos0/log"
)

var isPromptInteractive = prompt.IsInteractive
var confirmPrompt = prompt.Confirm
var selectPrompt = prompt.Select
var selectMultiplePrompt = prompt.SelectMultiple
var commitBinaryTransaction = config.CommitBinaryTransaction

// installParams captures all parameters needed to fetch, save, and
// record a binary in the config.
type installParams struct {
	URL      string
	Provider string // empty auto-detects

	// Path is the destination. With ResolvePath it may be a directory.
	Path  string
	Force bool

	FetchOpts providers.FetchOpts

	// ResolvePath joins a directory destination with the logical name and
	// asks before overwriting. System packages have no destination file.
	ResolvePath bool

	// ConfigPath marks Path as a stored config path: the installer expands it
	// with config.ExpandStoredPath and records ConfigPath itself, unexpanded.
	ConfigPath string

	Pinned bool

	// MinAgeDays, when set, replaces the stored minimum release age.
	MinAgeDays *int

	// AllowProviderFallback retries with provider auto-detection when a stored
	// provider no longer yields a compatible release asset.
	AllowProviderFallback bool

	// LogicalName is the stable command name. It is deliberately distinct from
	// the provider's versioned source asset.
	LogicalName string

	// AppBundle is the persisted DMG bundle identity for a managed system
	// package. It is distinct from a requested package command name.
	AppBundle string

	// RequestedAppBundle is the optional system-package name supplied for this
	// install, interpreted as an explicit DMG bundle identity. PackageName still
	// reaches providers as the release-product selection hint.
	RequestedAppBundle string

	// CompletionShell is the optional automatic completion shell selection. A
	// non-nil empty value explicitly disables future automatic refresh.
	CompletionShell *string

	// fetched is the release a new install already selected and downloaded; the
	// lifecycle of its kind installs it instead of fetching again.
	fetched *fetchedRelease
}

// fetchedRelease is the single selection pass of a new install: the provider
// and the downloaded candidate it ranked best among every kind.
type fetchedRelease struct {
	provider providers.Provider
	file     *providers.File
}

// release returns the prefetched release, or fetches one with fetchOpts.
func (opts installParams) release(fetchOpts providers.FetchOpts) (providers.Provider, *providers.File, error) {
	if opts.fetched != nil {
		return opts.fetched.provider, opts.fetched.file, nil
	}
	return fetchBinary(opts.URL, opts.Provider, fetchOpts, opts.AllowProviderFallback)
}

// binaryFetchRequest returns opts.FetchOpts extended with the automatic
// completion request of a binary install to destination, and the command that
// request names.
func binaryFetchRequest(opts installParams, destination string, existing *config.Binary) (providers.FetchOpts, string) {
	fetchOpts := opts.FetchOpts
	var command string
	fetchOpts.BundledCompletionShell, command = automaticCompletionFetchRequest(opts, destination, existing)
	fetchOpts.BundledCompletionCommand = command
	return fetchOpts, command
}

type installResult struct {
	Name    string
	Version string
	Path    string
}

func installBinary(opts installParams) (result *installResult, err error) {
	log.Debugf("Installing %q with provider=%q path=%q resolvePath=%t", opts.URL, opts.Provider, opts.Path, opts.ResolvePath)

	existing, minAgeDays, pinned := resolveInstallState(opts)
	// A stored path keeps its filename literal; a typed destination does not.
	destination := os.ExpandEnv(opts.Path)
	if opts.ConfigPath != "" {
		destination = config.ExpandStoredPath(opts.Path)
	}
	fetchOpts, automaticCommand := binaryFetchRequest(opts, destination, existing)

	p, pResult, err := opts.release(fetchOpts)
	if err != nil {
		return nil, err
	}
	inputClosed := false
	defer func() {
		if inputClosed {
			return
		}
		if closeErr := pResult.Close(); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
	}()
	log.Debugf("Fetched %s version %s from provider %q", pResult.Name, pResult.Version, p.GetID())

	if err := ensureReleaseAge(p.GetID(), pResult.Version, pResult.PublishedAt, minAgeDays); err != nil {
		return nil, err
	}
	if err := binfs.ValidatePortableName(pResult.Name); err != nil {
		return nil, fmt.Errorf("invalid provider executable name %q: %w", pResult.Name, err)
	}

	logicalName := opts.LogicalName
	if logicalName == "" {
		logicalName = assets.SanitizeName(pResult.Name, pResult.Version)
	}
	if opts.LogicalName == "" {
		if err := binfs.ValidatePortableName(logicalName); err != nil {
			return nil, fmt.Errorf("invalid provider executable name %q: %w", logicalName, err)
		}
	}

	resolvedPath := destination
	overwrite := opts.Force
	if opts.ResolvePath {
		resolvedPath, overwrite, err = checkFinalPath(resolvedPath, logicalName, overwrite, fetchOpts.NonInteractive)
		if err != nil {
			return nil, err
		}
	}
	log.Debugf("Resolved final install path to %q (overwrite=%t)", resolvedPath, overwrite)

	candidate, err := prepareStagedBinary(pResult, resolvedPath, binfs.New(fetchOpts.NonInteractive))
	// A close failure must stop the install before anything is published.
	inputClosed = true
	if closeErr := pResult.Close(); closeErr != nil {
		candidate.Discard()
		err = errors.Join(err, closeErr)
	}
	if err != nil {
		return nil, fmt.Errorf("error installing binary: %w", err)
	}
	defer candidate.Discard()
	hashString := candidate.Hash

	configPath, err := resolveTrackedConfigPath(opts, resolvedPath)
	if err != nil {
		return nil, err
	}

	installed := &config.Binary{
		RemoteName:         logicalName,
		Path:               configPath,
		Version:            pResult.Version,
		Hash:               hashString,
		URL:                opts.URL,
		Provider:           p.GetID(),
		InstallMode:        config.InstallModeBinary,
		PackagePath:        pResult.PackagePath,
		SourceAsset:        pResult.SourceAsset,
		SelectionIntent:    installedSelectionIntent(pResult, fetchOpts, existing),
		ReleaseTagPrefix:   pResult.ReleaseTagPrefix,
		DownloadIntegrity:  config.CloneIntegrityRecord(pResult.DownloadIntegrity),
		InstalledIntegrity: installedIntegrityRecord(pResult.InstalledIntegrity, hashString),
		CompletionShell:    config.CloneCompletionShell(opts.CompletionShell),
		Pinned:             pinned,
		MinAgeDays:         minAgeDays,
	}
	publication := binfs.NewPublication(candidate, resolvedPath, overwrite)
	transactionID := digest.Bytes([]byte(candidate.Path))
	err = commitBinaryTransaction(config.BinaryTransaction{
		ID:                      transactionID,
		Intended:                installed,
		DestinationPath:         resolvedPath,
		ReserveRollbackArtifact: publication.ReserveBackup,
		Publish:                 publication.Publish,
		Rollback:                publication.Rollback,
		Cleanup:                 publication.Cleanup,
	})
	if errors.Is(err, binfs.ErrDestinationExists) {
		return nil, fmt.Errorf("%w; use --force to overwrite", err)
	}
	if err != nil {
		return nil, err
	}
	warnDuplicateManagedHash(installed.Path, installed.Hash)
	log.Debugf("Saved installed binary config for %q at %s", logicalName, configPath)
	refreshAutomaticCompletion(configPath, pResult, automaticCommand)

	return &installResult{
		Name:    logicalName,
		Version: pResult.Version,
		Path:    configPath,
	}, nil
}

func installedIntegrityRecord(record *config.IntegrityRecord, installedHash string) *config.IntegrityRecord {
	if record == nil || !digest.Matches(record.Observed, installedHash) {
		return nil
	}
	return config.CloneIntegrityRecord(record)
}

func installedSelectionIntent(file *providers.File, fetchOpts providers.FetchOpts, existing *config.Binary) *config.SelectionDescriptor {
	if file != nil && file.SelectionIntent != nil {
		return config.CloneSelectionDescriptor(file.SelectionIntent)
	}
	if fetchOpts.SelectionIntent != nil {
		return config.CloneSelectionDescriptor(fetchOpts.SelectionIntent)
	}
	if existing != nil {
		return config.CloneSelectionDescriptor(existing.SelectionIntent)
	}
	return nil
}

func fetchBinary(url, forcedProvider string, fetchOpts providers.FetchOpts, allowProviderFallback bool) (providers.Provider, *providers.File, error) {
	p, err := newProvider(url, forcedProvider)
	if err != nil {
		return nil, nil, err
	}
	log.Debugf("Using provider '%s' for '%s'", p.GetID(), url)
	log.Debugf("Fetch options for %q: version=%q all=%t kinds=%v package-type=%q package-name=%q package-path=%q", url, fetchOpts.Version, fetchOpts.All, fetchOpts.Kinds, fetchOpts.PackageType, fetchOpts.PackageName, fetchOpts.PackagePath)

	pResult, err := p.Fetch(&fetchOpts)
	if err == nil {
		return p, pResult, nil
	}
	log.WithError(err).Debugf("Provider '%s' fetch failed for '%s'", p.GetID(), url)

	if !allowProviderFallback || strings.TrimSpace(forcedProvider) == "" || !isCompatibilityError(err) {
		return nil, nil, err
	}

	fallbackProvider, fallbackErr := newProvider(url, "")
	if fallbackErr != nil {
		return nil, nil, err
	}
	if fallbackProvider.GetID() == p.GetID() {
		return nil, nil, err
	}
	log.Warnf("Provider %q did not yield a compatible asset for %s, retrying with auto-detection", forcedProvider, url)
	log.Debugf("Using fallback provider '%s' for '%s'", fallbackProvider.GetID(), url)

	fallbackResult, fallbackFetchErr := fallbackProvider.Fetch(&fetchOpts)
	if fallbackFetchErr != nil {
		log.WithError(fallbackFetchErr).Debugf("Fallback provider '%s' fetch failed for '%s'", fallbackProvider.GetID(), url)
		return nil, nil, err
	}

	return fallbackProvider, fallbackResult, nil
}

// isCompatibilityError reports that a source has no asset compatible with this
// install, so another provider or install mode may still succeed. A stored
// selection that went missing is not one: falling back would silently change
// what the user chose.
func isCompatibilityError(err error) bool {
	if errors.Is(err, assets.ErrUnavailablePersistedSelection) || errors.Is(err, assets.ErrNoEligibleArchiveMember) {
		return false
	}
	return errors.Is(err, assets.ErrNoCompatibleFiles) || errors.Is(err, systempackage.ErrIncompatible)
}

func existingConfigBinary(opts installParams) *config.Binary {
	if opts.ConfigPath != "" {
		return config.Get().Bins[opts.ConfigPath]
	}
	return managedBinaryAt(config.Get().Bins, opts.Path)
}

func resolveInstallState(opts installParams) (*config.Binary, int, bool) {
	existing := existingConfigBinary(opts)

	minAgeDays := 0
	pinned := opts.Pinned
	if existing != nil {
		minAgeDays = existing.MinAgeDays
		pinned = pinned || existing.Pinned
	}
	if opts.MinAgeDays != nil {
		minAgeDays = *opts.MinAgeDays
	}

	return existing, minAgeDays, pinned
}

func resolveTrackedConfigPath(opts installParams, resolvedPath string) (string, error) {
	if len(opts.ConfigPath) > 0 {
		return opts.ConfigPath, nil
	}

	configPath, err := filepath.Abs(resolvedPath)
	if err != nil {
		return "", fmt.Errorf("error converting to absolute path: %w", err)
	}
	return configPath, nil
}

func persistInstalledBinary(bin *config.Binary) error {
	if err := config.UpsertBinaries(bin); err != nil {
		return err
	}

	warnDuplicateManagedHash(bin.Path, bin.Hash)
	return nil
}

var (
	errReleaseTooNew     = errors.New("release is newer than the minimum age")
	errReleaseAgeUnknown = errors.New("release publication time is unavailable")
)

// releaseAgeError keeps the user-facing message while exposing which rule
// rejected the release.
type releaseAgeError struct {
	kind error
	msg  string
}

func (e *releaseAgeError) Error() string { return e.msg }
func (e *releaseAgeError) Unwrap() error { return e.kind }

// ensureReleaseAge enforces a binary's minimum release age. It returns
// errReleaseAgeUnknown when the provider exposes no publication time and
// errReleaseTooNew when the release is younger than minAgeDays.
func ensureReleaseAge(providerID, version string, publishedAt *time.Time, minAgeDays int) error {
	if minAgeDays == 0 {
		return nil
	}
	if publishedAt == nil {
		return &releaseAgeError{errReleaseAgeUnknown, fmt.Sprintf("provider %q does not expose release publication time for version %s", providerID, version)}
	}

	if publishedAt.After(time.Now().AddDate(0, 0, -minAgeDays)) {
		return &releaseAgeError{errReleaseTooNew, fmt.Sprintf(
			"release %s from provider %q is only %d days old; requires at least %d days",
			version,
			providerID,
			int(time.Since(*publishedAt).Hours()/24),
			minAgeDays,
		)}
	}

	return nil
}

// checkFinalPath turns a directory destination into a file path and asks
// before overwriting an existing file unless overwrite is already allowed.
func checkFinalPath(path, fileName string, overwrite, nonInteractive bool) (string, bool, error) {
	fi, err := os.Stat(path)
	if err != nil && !os.IsNotExist(err) {
		return "", overwrite, err
	}

	finalPath := path

	if fi != nil && fi.IsDir() {
		finalPath = filepath.Join(path, fileName)
	}

	if _, err := os.Stat(finalPath); err == nil {
		if overwrite {
			return finalPath, true, nil
		}

		if nonInteractive || !isPromptInteractive() {
			return "", overwrite, fmt.Errorf("path %s already exists, use --force to overwrite", finalPath)
		}

		if err := confirmPrompt(fmt.Sprintf("Path %s already exists. Overwrite?", finalPath)); err != nil {
			return "", overwrite, err
		}

		overwrite = true
	}

	return finalPath, overwrite, nil
}

func warnDuplicateManagedHash(installedPath, hash string) {
	if duplicatePath, ok := findManagedDuplicateByHash(config.Get().Bins, installedPath, hash); ok {
		log.Warnf("binary %s has the same hash as managed binary %s", installedPath, duplicatePath)
	}
}

func findManagedDuplicateByHash(bins map[string]*config.Binary, installedPath, hash string) (string, bool) {
	for path, b := range bins {
		if path == installedPath {
			continue
		}
		if b.Hash != hash {
			continue
		}
		return path, true
	}

	return "", false
}
