package systempackage

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/aaronflorey/bin/pkg/binfs"
	"github.com/aaronflorey/bin/pkg/prompt"
)

// Manager runs the platform's package-manager commands. Its fields are the
// seams tests replace; NewManager sets the production values.
type Manager struct {
	// Exec builds a command to run, like exec.Command.
	Exec func(name string, args ...string) *exec.Cmd
	// ApplicationsDir is where app bundles are installed.
	ApplicationsDir string
	// Interactive reports whether the user can be prompted.
	Interactive func() bool
	// ConfirmSign asks whether to ad-hoc sign an unsigned app, defaulting to no.
	ConfirmSign func(message string) error
	// ValidateExecutable rejects a file that is not a runnable payload. It is
	// supplied by the caller because pkg/assets depends on this package.
	ValidateExecutable func(path, name string) error
}

// NewManager returns a Manager for the host. validateExecutable checks app
// bundle executables before they are copied.
func NewManager(validateExecutable func(path, name string) error) *Manager {
	return &Manager{
		Exec:               exec.Command,
		ApplicationsDir:    "/Applications",
		Interactive:        prompt.IsInteractive,
		ConfirmSign:        prompt.ConfirmDefaultNo,
		ValidateExecutable: validateExecutable,
	}
}

// Installed describes a tracked system package for uninstall.
type Installed struct {
	Type string
	// Path is the expanded path of the tracked executable.
	Path       string
	RemoteName string
	AppBundle  string
}

// StageArtifact copies a downloaded package into a temporary file whose
// extension matches packageType, as package managers expect. The caller owns
// and must remove the returned path; src is not closed.
func StageArtifact(packageType string, src io.Reader) (string, error) {
	return binfs.CreateTempFrom("", "bin-system-package-*."+NormalizeType(packageType), src)
}

// Install installs a package artifact with its type's package manager. App
// bundle types are installed with InstallDMG or InstallAppBundle instead.
func (m *Manager) Install(packageType, artifactPath string) error {
	info, _ := lookupType(packageType)
	if len(info.install) == 0 {
		return fmt.Errorf("unsupported package type %q", packageType)
	}
	argv := append(slices.Clone(info.install), artifactPath)
	if out, err := m.Exec(argv[0], argv[1:]...).CombinedOutput(); err != nil {
		return fmt.Errorf("failed to install %s package: %v (%s)", packageType, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Uninstall removes the package that owns the tracked executable.
func (m *Manager) Uninstall(pkg Installed) error {
	packageType := NormalizeType(pkg.Type)
	if packageType == "" {
		return fmt.Errorf("missing package type metadata for %s", pkg.Path)
	}
	packageID, err := m.installedPackageID(pkg, packageType)
	if err != nil {
		return err
	}
	if packageID == "" {
		return fmt.Errorf("could not determine installed package identifier for %s", pkg.Path)
	}
	if IsBundleType(packageType) {
		if err := os.RemoveAll(packageID); err != nil {
			return fmt.Errorf("failed to remove app bundle %q: %w", packageID, err)
		}
		return nil
	}

	info := packageTypes[packageType]
	if len(info.uninstall) == 0 {
		return fmt.Errorf("unsupported package type %q", packageType)
	}
	argv := append(slices.Clone(info.uninstall), packageID)
	if out, err := m.Exec(argv[0], argv[1:]...).CombinedOutput(); err != nil {
		return fmt.Errorf("failed to uninstall %s package %q: %v (%s)", packageType, packageID, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// installedPackageID asks the package manager which package owns the tracked
// executable. For an app bundle type it is the bundle's path.
func (m *Manager) installedPackageID(pkg Installed, packageType string) (string, error) {
	switch {
	case packageType == typeFlatpak:
		return m.flatpakApplicationID(pkg)
	case IsBundleType(packageType):
		bundlePath, err := m.ManagedBundlePath(pkg.AppBundle)
		if err != nil {
			return "", fmt.Errorf("%w for %s", err, pkg.Path)
		}
		if !pathWithin(bundlePath, pkg.Path) {
			return "", fmt.Errorf("tracked executable %q does not belong to app bundle %q", pkg.Path, pkg.AppBundle)
		}
		return bundlePath, nil
	}
	info := packageTypes[packageType]
	if len(info.owner) == 0 {
		return "", fmt.Errorf("unsupported package type %q", packageType)
	}
	argv := append(slices.Clone(info.owner), pkg.Path)
	out, err := m.Exec(argv[0], argv[1:]...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("failed to resolve %s owner for %s: %v", packageType, pkg.Path, err)
	}
	return info.parseOwner(string(out)), nil
}

func (m *Manager) flatpakApplicationID(pkg Installed) (string, error) {
	base := filepath.Base(pkg.Path)
	if strings.Count(base, ".") >= 2 {
		return base, nil
	}
	out, err := m.Exec("flatpak", "list", "--columns=application,command").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("failed to resolve flatpak app for %s: %v", pkg.Path, err)
	}
	for line := range strings.Lines(string(out)) {
		fields := strings.Fields(line)
		if len(fields) >= 2 && (fields[1] == base || fields[1] == pkg.RemoteName) {
			return fields[0], nil
		}
	}
	return "", fmt.Errorf("failed to resolve flatpak app id for %s", pkg.Path)
}

// SnapshotPathCommands maps every executable name on PATH to the first file
// providing it, so a package install can be diffed for the commands it adds.
func SnapshotPathCommands() map[string]string {
	commands := map[string]string{}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if _, exists := commands[entry.Name()]; exists || entry.IsDir() {
				continue
			}
			if info, err := entry.Info(); err == nil && info.Mode()&0o111 != 0 {
				commands[entry.Name()] = filepath.Join(dir, entry.Name())
			}
		}
	}
	return commands
}

// ResolveInstalledCommand finds the executable a package install exposed. A
// non-empty commandName is looked up on PATH; otherwise the single command
// added since the before snapshot is used. It returns the executable path and
// the command name.
func (m *Manager) ResolveInstalledCommand(commandName string, before map[string]string) (string, string, error) {
	if strings.TrimSpace(commandName) != "" {
		resolved, err := LookPath(commandName)
		if err != nil {
			return "", "", fmt.Errorf("system-package install succeeded but command %q was not found on PATH", commandName)
		}
		return resolved, filepath.Base(commandName), nil
	}

	var added []string
	for name := range SnapshotPathCommands() {
		if _, existed := before[name]; !existed {
			added = append(added, name)
		}
	}
	slices.Sort(added)

	switch len(added) {
	case 0:
		return "", "", errors.New("system package did not expose a new command on PATH; pass an explicit command name as the second argument")
	case 1:
		resolved, err := LookPath(added[0])
		if err != nil {
			return "", "", fmt.Errorf("resolved command %q is not available on PATH", added[0])
		}
		return resolved, added[0], nil
	default:
		return "", "", fmt.Errorf("system package exposed multiple commands (%s); pass the command name as the second argument", strings.Join(added, ", "))
	}
}

// pathWithin reports whether path is strictly inside root.
func pathWithin(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != "." && filepath.IsLocal(rel)
}

func firstLine(value string) string {
	for line := range strings.Lines(value) {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}
