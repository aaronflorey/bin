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

type lifecycleStrategy struct {
	install           func(installParams) (*installResult, error)
	applyRequestFetch func(string, *providers.FetchOpts)
}

var lifecycleRegistry = map[string]lifecycleStrategy{
	config.InstallModeBinary: {
		install: installBinary,
		applyRequestFetch: func(requestedName string, fetchOpts *providers.FetchOpts) {
			if requestedName != "" {
				fetchOpts.PackageName = filepath.Base(requestedName)
			}
		},
	},
	config.InstallModeSystemPackage: {
		install: installSystemPackage,
		applyRequestFetch: func(requestedName string, fetchOpts *providers.FetchOpts) {
			fetchOpts.SystemPackage = true
			fetchOpts.PackageName = requestedName
			fetchOpts.PackageType = systempackage.NormalizeType(fetchOpts.PackageType)
		},
	},
}

// applyStoredFetch makes a fetch select the same release product a managed
// binary was installed from.
func applyStoredFetch(b *config.Binary, fetchOpts *providers.FetchOpts) error {
	if b.IsSystemPackage() {
		packageType := systempackage.NormalizeType(b.PackageType)
		if packageType == "" {
			return fmt.Errorf("binary %s is in system-package mode but has no package_type metadata", b.Path)
		}
		fetchOpts.SystemPackage = true
		fetchOpts.PackageType = packageType
	} else if err := validateStoredBinaryForReuse(b); err != nil {
		return err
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

func requestedInstallModes(strictSystemPackage, preferSystemPackage bool, requestedPath string) []string {
	if strictSystemPackage {
		return []string{config.InstallModeSystemPackage}
	}
	if systemPackagePathLooksExplicit(requestedPath) {
		return []string{config.InstallModeBinary}
	}
	if preferSystemPackage {
		return []string{config.InstallModeSystemPackage, config.InstallModeBinary}
	}
	return []string{config.InstallModeBinary, config.InstallModeSystemPackage}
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
