package cmd

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/aaronflorey/bin/pkg/assets"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/providers"
	"github.com/aaronflorey/bin/pkg/systempackage"
	"github.com/caarlos0/log"
)

// lifecycleStrategy installs a fetched release the way its install mode
// requires. Direct binaries and system packages (including app bundles) differ
// in destination, persistence and removal.
type lifecycleStrategy struct {
	install func(installParams) (*installResult, error)
}

var lifecycleRegistry = map[string]lifecycleStrategy{
	config.InstallModeBinary:        {install: installBinary},
	config.InstallModeSystemPackage: {install: installSystemPackage},
}

// installModeForKind maps the kind of a selected candidate to the install mode
// that installs and later manages it.
func installModeForKind(kind assets.Kind) string {
	if slices.Contains(assets.SystemPackageKinds, kind) {
		return config.InstallModeSystemPackage
	}
	return config.InstallModeBinary
}

// requestedKinds says which kinds of candidate a new install may select. A
// strict system-package request admits only system kinds and an explicit
// destination path only binaries; otherwise every kind competes.
func requestedKinds(strictSystemPackage bool, requestedPath string) []assets.Kind {
	if strictSystemPackage {
		return assets.SystemPackageKinds
	}
	if systemPackagePathLooksExplicit(requestedPath) {
		return []assets.Kind{assets.KindBinary}
	}
	return nil
}

// applyRequestedName makes the requested command name the product the
// selection aims for.
func applyRequestedName(requestedName string, fetchOpts *providers.FetchOpts) {
	if requestedName != "" {
		fetchOpts.PackageName = filepath.Base(requestedName)
	}
}

// installRelease installs a source that has no managed entry. One fetch ranks
// the candidates of every allowed kind together and downloads the best; the
// lifecycle of that candidate's kind then installs it.
func installRelease(opts installParams) (*installResult, error) {
	existing := existingConfigBinary(opts)
	destination := os.ExpandEnv(opts.Path)
	fetchOpts, _ := binaryFetchRequest(opts, destination, existing)

	p, file, err := fetchBinary(opts.URL, opts.Provider, fetchOpts, opts.AllowProviderFallback)
	if err != nil {
		return nil, err
	}
	opts.fetched = &fetchedRelease{provider: p, file: file}

	mode := installModeForKind(file.Kind)
	if mode == config.InstallModeSystemPackage {
		// System packages have no destination file.
		opts.Path, opts.ResolvePath = "", false
		if packageType, ok := systempackage.DetectType(file.Name); ok {
			logSystemPackageSelected(packageType, opts.RequestedAppBundle)
		}
	}
	log.Debugf("Selected %s %q (%s) for %q", file.Kind, file.SourceAsset, mode, opts.URL)
	return lifecycleForMode(mode).install(opts)
}

// applyStoredFetch makes a fetch select the same release product a managed
// binary was installed from.
func applyStoredFetch(b *config.Binary, fetchOpts *providers.FetchOpts) error {
	fetchOpts.PreferSystemPackage = false
	if b.IsSystemPackage() {
		packageType := systempackage.NormalizeType(b.PackageType)
		if packageType == "" {
			return fmt.Errorf("binary %s is in system-package mode but has no package_type metadata", b.Path)
		}
		fetchOpts.Kinds = []assets.Kind{systemKindOf(packageType)}
		fetchOpts.PackageType = packageType
	} else if err := validateStoredBinaryForReuse(b); err != nil {
		return err
	} else {
		fetchOpts.Kinds = []assets.Kind{assets.KindBinary}
	}

	fetchOpts.PackagePath = b.PackagePath
	// remote_name is the user-facing logical identity, not a versioned source
	// asset hint. For a DMG, the bundle identity reaches the installer
	// separately through installParams.
	fetchOpts.PackageName = b.RemoteName
	fetchOpts.ReleaseTagPrefix = storedLane(b)
	fetchOpts.SelectionIntent = assets.StoredSelectionDescriptor(b)
	if !b.IsSystemPackage() && fetchOpts.SelectionIntent != nil && fetchOpts.SelectionIntent.ArchiveMember == "" {
		// A decompressed standalone filename is not an archive-member constraint.
		fetchOpts.PackagePath = ""
	}
	return nil
}

func validateStoredBinaryForReuse(b *config.Binary) error {
	if assets.IsKnownNonRunnableName(b.RemoteName) || assets.IsKnownNonRunnableName(b.SourceAsset) || assets.IsKnownNonRunnableName(b.PackagePath) {
		return fmt.Errorf("stored entry %s has unsafe artifact metadata; remove the managed entry and reinstall it", b.Path)
	}
	ep := b.ExpandedPath()
	if _, err := os.Stat(ep); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if err := assets.ValidateRunnablePayload(ep, b.SourceAsset); err != nil {
		return fmt.Errorf("stored entry %s is not a runnable binary and cannot be updated safely; remove the managed entry and reinstall it: %w", b.Path, err)
	}
	return nil
}

// systemKindOf is the kind of asset a stored system package type installs from.
func systemKindOf(packageType string) assets.Kind {
	if packageType == systempackage.TypeApp {
		return assets.KindAppBundle
	}
	return assets.KindSystemPackage
}

func lifecycleForMode(mode string) lifecycleStrategy {
	strategy, ok := lifecycleRegistry[config.EffectiveInstallMode(mode)]
	if ok {
		return strategy
	}

	return lifecycleRegistry[config.InstallModeBinary]
}

// checkDirectBinaryResolved keeps direct-binary lifecycle work from touching
// an executable while a prior publication is awaiting recovery. System-package
// records have no direct-binary rollback state.
func checkDirectBinaryResolved(path string, binary *config.Binary) error {
	if binary.IsSystemPackage() {
		return nil
	}
	return config.CheckBinaryResolved(path)
}

func ensureDirectBinariesResolved(bins map[string]*config.Binary) error {
	for _, path := range slices.Sorted(maps.Keys(bins)) {
		if err := checkDirectBinaryResolved(path, bins[path]); err != nil {
			return err
		}
	}
	return nil
}

// storedInstallParams reinstalls a managed binary from its stored metadata, for
// update, ensure and install of an existing entry. Path stays unexpanded
// because ConfigPath marks it as a stored path that the installer expands
// with config.ExpandStoredPath.
func storedInstallParams(b *config.Binary, url string, fetchOpts providers.FetchOpts) installParams {
	return installParams{
		URL:                   url,
		Provider:              b.Provider,
		Path:                  b.Path,
		Force:                 true,
		FetchOpts:             fetchOpts,
		ResolvePath:           !b.IsSystemPackage(),
		ConfigPath:            b.Path,
		AllowProviderFallback: b.Provider != "",
		LogicalName:           b.RemoteName,
		AppBundle:             b.AppBundle,
	}
}

// reinstallStored reinstalls b from its stored metadata. A record from before
// selection intents was stored with a package path that the latest archive may
// no longer contain, so that one failure retries without the path.
func reinstallStored(b *config.Binary, opts installParams) (*installResult, error) {
	strategy := lifecycleForMode(b.InstallMode)
	res, err := strategy.install(opts)
	if err != nil && !b.IsSystemPackage() && opts.FetchOpts.SelectionIntent == nil && opts.FetchOpts.PackagePath != "" && isPackagePathSelectionError(err) {
		log.Warnf("%s package path %q did not match the latest archive; retrying without package path", b.ExpandedPath(), opts.FetchOpts.PackagePath)
		opts.FetchOpts.PackagePath = ""
		return strategy.install(opts)
	}
	return res, err
}

func isPackagePathSelectionError(err error) bool {
	return errors.Is(err, assets.ErrNoEligibleArchiveMember) || errors.Is(err, assets.ErrInvalidArchiveMemberSelection)
}
