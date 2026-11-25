package systempackage

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/aaronflorey/bin/pkg/prompt"
	"github.com/caarlos0/log"
)

const appSuffix = ".app"

// App is an app bundle installed from a DMG or an app archive.
type App struct {
	// BundleName is the bundle directory name, such as "Tool.app".
	BundleName     string
	ExecutablePath string
}

// Name is the bundle name without its .app suffix, used as the tracked command.
func (a App) Name() string {
	return TrimAppSuffix(a.BundleName)
}

// AppIdentity says which app bundle in a DMG or extracted archive to install. Sources are tried in
// order: requested for this install, stored from a previous install, then the
// legacy tracked name. With none, the image must hold exactly one bundle.
type AppIdentity struct {
	Requested, Stored, Legacy string
}

// TrimAppSuffix removes a trailing ".app", ignoring case.
func TrimAppSuffix(name string) string {
	if len(name) >= len(appSuffix) && strings.EqualFold(name[len(name)-len(appSuffix):], appSuffix) {
		return name[:len(name)-len(appSuffix)]
	}
	return name
}

// ManagedBundlePath returns where a tracked app bundle lives in the
// applications directory, rejecting names that are not a plain bundle name.
func (m *Manager) ManagedBundlePath(bundleName string) (string, error) {
	trimmed := strings.TrimSpace(bundleName)
	if trimmed == "" {
		return "", errors.New("missing app bundle metadata")
	}
	if trimmed != bundleName || filepath.Base(trimmed) != trimmed || strings.ContainsAny(trimmed, `/\`) || TrimAppSuffix(trimmed) == trimmed {
		return "", fmt.Errorf("invalid app bundle metadata %q", bundleName)
	}
	return filepath.Join(m.ApplicationsDir, trimmed), nil
}

// ManagedExecutablePath returns where the executable of a tracked app bundle
// lives, from its bundle name and executable name.
func (m *Manager) ManagedExecutablePath(bundleName, executable string) (string, error) {
	bundlePath, err := m.ManagedBundlePath(bundleName)
	if err != nil {
		return "", err
	}
	return filepath.Join(bundleExecutableDir(bundlePath), executable), nil
}

func bundleExecutableDir(bundlePath string) string {
	return filepath.Join(bundlePath, "Contents", "MacOS")
}

// attachStdin answers the license agreement that some disk images embed:
// hdiutil reads it from stdin and cancels the attach when nobody answers.
const attachStdin = "Y\n"

// InstallDMG copies the selected app bundle from a DMG into the applications
// directory and offers to ad-hoc sign it when it is unsigned.
func (m *Manager) InstallDMG(artifactPath string, identity AppIdentity, nonInteractive bool) (App, error) {
	mountPoint, err := os.MkdirTemp("", "bin-dmg-mount-*")
	if err != nil {
		return App{}, err
	}
	defer os.RemoveAll(mountPoint)

	attach := m.Exec("hdiutil", "attach", "-nobrowse", "-readonly", "-mountpoint", mountPoint, artifactPath)
	attach.Stdin = strings.NewReader(attachStdin)
	// Without a pager override, hdiutil pipes the license text through one.
	attach.Env = append(attach.Environ(), "PAGER=cat")
	out, err := attach.CombinedOutput()
	if err != nil {
		return App{}, fmt.Errorf("failed to mount dmg: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	defer m.detach(mountPoint)

	return m.installBundle(mountPoint, identity, nonInteractive)
}

// InstallAppBundle copies the selected app bundle from a directory holding an
// extracted app archive into the applications directory.
func (m *Manager) InstallAppBundle(extractedRoot string, identity AppIdentity, nonInteractive bool) (App, error) {
	return m.installBundle(extractedRoot, identity, nonInteractive)
}

// installBundle installs the app bundle that root holds, validating it before
// any copy or signing side effect.
func (m *Manager) installBundle(root string, identity AppIdentity, nonInteractive bool) (App, error) {
	bundlePath, err := resolveBundle(root, identity)
	if err != nil {
		return App{}, err
	}
	sourceExecutable, err := m.resolveSourceExecutable(root, bundlePath)
	if err != nil {
		return App{}, err
	}

	bundleName := filepath.Base(bundlePath)
	targetPath := filepath.Join(m.ApplicationsDir, bundleName)
	relativeExecutable, err := filepath.Rel(bundlePath, sourceExecutable)
	if err != nil {
		return App{}, fmt.Errorf("resolve app executable path: %w", err)
	}
	out, err := m.Exec("ditto", bundlePath, targetPath).CombinedOutput()
	if err != nil {
		return App{}, fmt.Errorf("failed to install app bundle %s: %v (%s)", bundleName, err, strings.TrimSpace(string(out)))
	}
	if _, err := os.Stat(targetPath); err != nil {
		return App{}, fmt.Errorf("app bundle %s was not installed to %s", bundleName, m.ApplicationsDir)
	}
	if err := m.offerToSign(targetPath, nonInteractive); err != nil {
		return App{}, err
	}
	return App{BundleName: bundleName, ExecutablePath: filepath.Join(targetPath, relativeExecutable)}, nil
}

// resolveSourceExecutable validates the executable before any copy or
// signing side effect. Both the bundle and executable must remain inside the
// mounted image and selected bundle after symlink resolution.
func (m *Manager) resolveSourceExecutable(mountPoint, bundlePath string) (string, error) {
	canonicalMount, err := filepath.EvalSymlinks(mountPoint)
	if err != nil {
		return "", fmt.Errorf("resolve app source root: %w", err)
	}
	canonicalBundle, err := filepath.EvalSymlinks(bundlePath)
	if err != nil {
		return "", fmt.Errorf("resolve app bundle: %w", err)
	}
	if !pathWithin(canonicalMount, canonicalBundle) {
		return "", fmt.Errorf("app bundle %q escapes its source root", filepath.Base(bundlePath))
	}
	executable, err := resolveAppBundleExecutable(canonicalBundle)
	if err != nil {
		return "", err
	}
	canonicalExecutable, err := filepath.EvalSymlinks(executable)
	if err != nil {
		return "", fmt.Errorf("resolve app executable %q: %w", filepath.Base(executable), err)
	}
	if !pathWithin(canonicalBundle, canonicalExecutable) {
		return "", fmt.Errorf("app bundle %q executable escapes bundle", filepath.Base(bundlePath))
	}
	if err := m.ValidateExecutable(canonicalExecutable, filepath.Base(canonicalExecutable)); err != nil {
		return "", fmt.Errorf("app bundle %q contains an invalid executable: %w", filepath.Base(bundlePath), err)
	}
	relativeExecutable, err := filepath.Rel(canonicalBundle, canonicalExecutable)
	if err != nil {
		return "", fmt.Errorf("resolve app executable path: %w", err)
	}
	return filepath.Join(bundlePath, relativeExecutable), nil
}

func (m *Manager) offerToSign(appPath string, nonInteractive bool) error {
	if err := m.Exec("codesign", "--verify", "--deep", "--strict", appPath).Run(); err == nil {
		return nil
	}

	name := filepath.Base(appPath)
	if nonInteractive || !m.Interactive() {
		log.Warnf("Installed app %s is unsigned; leaving it unsigned because prompts are disabled", name)
		return nil
	}
	if err := m.ConfirmSign(fmt.Sprintf("%s is unsigned. Trust it by applying an ad-hoc signature?", name)); err != nil {
		if errors.Is(err, prompt.ErrAborted) {
			log.Warnf("Installed app %s remains unsigned", name)
			return nil
		}
		return err
	}

	out, err := m.Exec("codesign", "--force", "--sign", "-", "--deep", appPath).CombinedOutput()
	if err != nil {
		return fmt.Errorf("failed to sign app bundle %s: %v (%s)", name, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (m *Manager) detach(mountPoint string) {
	out, err := m.Exec("hdiutil", "detach", mountPoint).CombinedOutput()
	if err != nil {
		log.Warnf("failed to detach dmg at %s: %v (%s)", mountPoint, err, strings.TrimSpace(string(out)))
	}
}

type bundleCandidate struct {
	path     string
	name     string
	identity string
}

// resolveBundle selects a top-level application bundle from a mounted image.
// A managed identity takes precedence over the legacy name, and an unnamed
// image may only be used when it has one eligible application bundle.
func resolveBundle(root string, identity AppIdentity) (string, error) {
	candidates, err := eligibleBundles(root)
	if err != nil {
		return "", err
	}

	wanted, source, err := identity.first()
	if err != nil {
		return "", err
	}
	if wanted == "" {
		switch len(candidates) {
		case 0:
			return "", errors.New("install source did not contain an eligible top-level app bundle")
		case 1:
			return candidates[0].path, nil
		default:
			names := make([]string, len(candidates))
			for i, candidate := range candidates {
				names[i] = candidate.name
			}
			return "", fmt.Errorf("install source contained multiple eligible app bundles (%s)", strings.Join(names, ", "))
		}
	}

	for _, candidate := range candidates {
		if candidate.identity == wanted {
			return candidate.path, nil
		}
	}
	return "", fmt.Errorf("install source did not contain %s app bundle %q", source, wanted)
}

func eligibleBundles(root string) ([]bundleCandidate, error) {
	canonicalRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, fmt.Errorf("resolve app source root: %w", err)
	}
	entries, err := os.ReadDir(canonicalRoot)
	if err != nil {
		return nil, fmt.Errorf("read app source root: %w", err)
	}

	candidates := make([]bundleCandidate, 0, len(entries))
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink != 0 || !entry.IsDir() || TrimAppSuffix(entry.Name()) == entry.Name() {
			continue
		}
		sourcePath := filepath.Join(root, entry.Name())
		candidatePath, err := filepath.EvalSymlinks(sourcePath)
		if err != nil {
			return nil, fmt.Errorf("resolve app bundle %q: %w", entry.Name(), err)
		}
		if !pathWithin(canonicalRoot, candidatePath) {
			return nil, fmt.Errorf("app bundle %q escapes its source root", entry.Name())
		}
		identity, err := normalizedIdentity(entry.Name())
		if err != nil {
			return nil, err
		}
		candidates = append(candidates, bundleCandidate{path: sourcePath, name: entry.Name(), identity: identity})
	}

	slices.SortFunc(candidates, func(a, b bundleCandidate) int { return cmp.Compare(a.name, b.name) })
	if err := rejectCollidingIdentities(candidates); err != nil {
		return nil, err
	}
	return candidates, nil
}

// rejectCollidingIdentities fails when two bundles normalize to one identity,
// such as "Tool.app" and "tool.APP". candidates must be sorted by name.
func rejectCollidingIdentities(candidates []bundleCandidate) error {
	byIdentity := make(map[string]string, len(candidates))
	for _, candidate := range candidates {
		if existing, ok := byIdentity[candidate.identity]; ok {
			return fmt.Errorf("install source contained colliding app bundle identities (%s, %s)", existing, candidate.name)
		}
		byIdentity[candidate.identity] = candidate.name
	}
	return nil
}

// first returns the normalized identity of the highest-priority non-blank
// source and which source it came from.
func (id AppIdentity) first() (identity, source string, err error) {
	for _, selection := range []struct{ value, source string }{
		{id.Requested, "requested"},
		{id.Stored, "stored"},
		{id.Legacy, "legacy"},
	} {
		if strings.TrimSpace(selection.value) == "" {
			continue
		}
		identity, err := normalizedIdentity(selection.value)
		if err != nil {
			return "", "", fmt.Errorf("invalid %s app bundle identity: %w", selection.source, err)
		}
		return identity, selection.source, nil
	}
	return "", "", nil
}

func normalizedIdentity(name string) (string, error) {
	identity := strings.TrimSpace(TrimAppSuffix(strings.TrimSpace(name)))
	if identity == "" {
		return "", errors.New("app bundle name is empty")
	}
	return strings.ToLower(identity), nil
}

func resolveAppBundleExecutable(appPath string) (string, error) {
	execDir := bundleExecutableDir(appPath)
	entries, err := os.ReadDir(execDir)
	if err != nil {
		return "", fmt.Errorf("failed to inspect app executable directory %s: %w", execDir, err)
	}

	appName := TrimAppSuffix(filepath.Base(appPath))
	var executables []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.Mode()&0o111 == 0 {
			continue
		}
		fullPath := filepath.Join(execDir, entry.Name())
		if strings.EqualFold(entry.Name(), appName) {
			return fullPath, nil
		}
		executables = append(executables, fullPath)
	}

	switch len(executables) {
	case 0:
		return "", fmt.Errorf("app bundle %s does not contain an executable in Contents/MacOS", filepath.Base(appPath))
	case 1:
		return executables[0], nil
	default:
		return "", fmt.Errorf("app bundle %s contains multiple executables in Contents/MacOS", filepath.Base(appPath))
	}
}
