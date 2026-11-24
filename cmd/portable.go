package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/aaronflorey/bin/pkg/binfs"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/systempackage"
)

// portableBinary is the export/import form of a managed binary: every
// config.Binary field except the machine-local ones, with the install path
// replaced by the executable name so the importer can choose a location.
//
// The embedded Binary carries the portable fields, so a new config.Binary
// field travels through export and import without edits here. The shadowing
// fields keep the machine-local ones out of the JSON in both directions.
type portableBinary struct {
	Name string `json:"name"`
	config.Binary

	Path                string                                       `json:"path,omitempty"`
	CompletionShell     *string                                      `json:"completion_shell,omitempty"`
	CompletionOwnership map[string]*config.CompletionOwnershipRecord `json:"completion_ownership,omitempty"`
}

func newPortableBinary(name string, binary *config.Binary) portableBinary {
	return portableBinary{Name: name, Binary: *config.CloneBinary(binary)}
}

// toBinary returns the record this export describes once installed at path.
// An export describes verification on another machine, so the installed
// integrity result is kept as provenance but marked as not locally verified.
func (p portableBinary) toBinary(path string) *config.Binary {
	binary := config.CloneBinary(&p.Binary)
	binary.Path = path
	if binary.InstalledIntegrity != nil {
		binary.InstalledIntegrity.Result = "imported"
	}
	return binary
}

func parsePortableBinaries(r io.Reader) ([]portableBinary, error) {
	var bins []portableBinary
	if err := json.NewDecoder(r).Decode(&bins); err != nil {
		return nil, err
	}
	for i, b := range bins {
		if err := validatePortableName(b.Name); err != nil {
			return nil, fmt.Errorf("binary at index %d has %w", i, err)
		}
	}
	return bins, nil
}

func validatePortableName(name string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("empty name")
	}
	if name != strings.TrimSpace(name) {
		return fmt.Errorf("invalid name %q: surrounding whitespace", name)
	}
	if err := binfs.ValidatePortableName(name); err != nil {
		return fmt.Errorf("invalid name %q: %w", name, err)
	}
	return nil
}

func importedBinaryPath(defaultPath string, binary portableBinary) (string, error) {
	if binary.IsSystemPackage() &&
		systempackage.NormalizeType(binary.PackageType) == systempackage.TypeDMG && binary.AppBundle != "" {
		return packageManager.ManagedExecutablePath(binary.AppBundle, binary.Name)
	}
	return filepath.Join(defaultPath, binary.Name), nil
}
