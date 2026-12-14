package cmd

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/aaronflorey/bin/pkg/assets"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/digest"
	"github.com/aaronflorey/bin/pkg/systempackage"
	"github.com/caarlos0/log"
)

var packageManager = systempackage.NewManager(assets.ValidateRunnablePayload)

func installSystemPackage(opts installParams) (*installResult, error) {
	p, pResult, err := opts.release(opts.FetchOpts)
	if err != nil {
		return nil, err
	}
	fetchedStreamOpen := true
	defer func() {
		if fetchedStreamOpen {
			_ = pResult.Close()
		}
	}()

	existing, minAgeDays, pinned := resolveInstallState(opts)
	if err := ensureReleaseAge(p.GetID(), pResult.Version, pResult.PublishedAt, minAgeDays); err != nil {
		return nil, err
	}

	pkgType, ok := systempackage.DetectType(pResult.Name)
	if !ok && pResult.Kind == assets.KindAppBundle {
		pkgType, ok = systempackage.TypeApp, true
	}
	if !ok {
		return nil, systempackage.NewCompatibilityError("selected artifact %q is not a supported system package", pResult.Name)
	}
	requiredType := systempackage.NormalizeType(opts.FetchOpts.PackageType)
	if requiredType != "" && pkgType != requiredType {
		return nil, systempackage.NewCompatibilityError("selected package type %q does not match required type %q", pkgType, requiredType)
	}

	var before map[string]string
	if !systempackage.IsBundleType(pkgType) {
		before = systempackage.SnapshotPathCommands()
	}

	// The stream must be closed before installing so a close failure cannot
	// leave a half-verified package installed.
	artifactPath, err := systempackage.StageArtifact(pkgType, pResult.Data)
	fetchedStreamOpen = false
	err = errors.Join(err, pResult.Close())
	if err != nil {
		if artifactPath != "" {
			_ = os.Remove(artifactPath)
		}
		return nil, err
	}
	defer os.Remove(artifactPath)

	var resolvedPath, trackedName, appBundle string
	if systempackage.IsBundleType(pkgType) {
		app, err := installAppBundle(pkgType, artifactPath, systempackage.AppIdentity{
			Requested: opts.RequestedAppBundle,
			Stored:    opts.AppBundle,
			Legacy:    opts.LogicalName,
		}, opts.FetchOpts.NonInteractive)
		if err != nil {
			return nil, err
		}
		resolvedPath, trackedName, appBundle = app.ExecutablePath, app.Name(), app.BundleName
	} else {
		if err := packageManager.Install(pkgType, artifactPath); err != nil {
			return nil, err
		}
		resolvedPath, trackedName, err = packageManager.ResolveInstalledCommand(opts.FetchOpts.PackageName, before)
		if err != nil {
			return nil, err
		}
	}
	if opts.LogicalName != "" {
		trackedName = opts.LogicalName
	}

	hashString, err := digest.File(resolvedPath)
	if err != nil {
		return nil, err
	}

	configPath, err := resolveTrackedConfigPath(opts, resolvedPath)
	if err != nil {
		return nil, err
	}

	if err := persistInstalledBinary(&config.Binary{
		RemoteName:        trackedName,
		Path:              configPath,
		Version:           pResult.Version,
		Hash:              hashString,
		URL:               opts.URL,
		Provider:          p.GetID(),
		InstallMode:       config.InstallModeSystemPackage,
		PackageType:       pkgType,
		AppBundle:         appBundle,
		PackagePath:       pResult.PackagePath,
		SourceAsset:       pResult.SourceAsset,
		SelectionIntent:   installedSelectionIntent(pResult, opts.FetchOpts, existing),
		ReleaseTagPrefix:  pResult.ReleaseTagPrefix,
		DownloadIntegrity: config.CloneIntegrityRecord(pResult.DownloadIntegrity),
		Pinned:            pinned,
		MinAgeDays:        minAgeDays,
	}); err != nil {
		return nil, err
	}

	return &installResult{Name: trackedName, Version: pResult.Version, Path: configPath}, nil
}

// installAppBundle installs the app bundle a staged DMG or app archive holds.
func installAppBundle(packageType, artifactPath string, identity systempackage.AppIdentity, nonInteractive bool) (systempackage.App, error) {
	if packageType == systempackage.TypeDMG {
		return packageManager.InstallDMG(artifactPath, identity, nonInteractive)
	}
	extracted, err := os.MkdirTemp("", "bin-app-extract-*")
	if err != nil {
		return systempackage.App{}, err
	}
	defer os.RemoveAll(extracted)
	if _, err := assets.ExtractAppBundle(artifactPath, extracted); err != nil {
		return systempackage.App{}, fmt.Errorf("failed to unpack app archive: %w", err)
	}
	return packageManager.InstallAppBundle(extracted, identity, nonInteractive)
}

func uninstallSystemPackage(b *config.Binary) error {
	return packageManager.Uninstall(systempackage.Installed{
		Type:       b.PackageType,
		Path:       b.ExpandedPath(),
		RemoteName: b.RemoteName,
		AppBundle:  b.AppBundle,
	})
}

func systemPackagePathLooksExplicit(path string) bool {
	trimmed := strings.TrimSpace(path)
	return trimmed != "" && (isExplicitTargetPath(trimmed) || strings.HasPrefix(trimmed, ".") || strings.HasPrefix(trimmed, "~"))
}

func logSystemPackageSelected(packageType, commandName string) {
	if commandName == "" {
		log.Infof("Installing using %s system package mode", packageType)
		return
	}
	log.Infof("Installing using %s system package mode (tracking command %s)", packageType, commandName)
}
