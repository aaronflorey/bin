package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/caarlos0/log"
	"github.com/moby/sys/atomicwriter"
)

// cfg is the in-memory copy of config.json. Every writer replaces it from the
// state it just loaded, so it follows the file after each operation.
var cfg config

var (
	ErrInvalidConfigKey       = errors.New("invalid config key")
	ErrBinaryRecoveryRequired = errors.New("binary has unresolved transaction state")

	errTransactionOwnershipMismatch = errors.New("transaction does not own unresolved state")
)

const configFileMode os.FileMode = 0o600

var (
	writeConfig = writeConfigLocked
	cfgMu       sync.Mutex
)

type config struct {
	// DefaultPath might not be expanded so it's important that
	// the caller expands this variable with os.ExpandEnv(string)
	// if necessary
	DefaultPath  string `json:"default_path"`
	DefaultChmod string `json:"default_chmod,omitempty"`
	// UseGHAuth is true when the key is absent from the file (see
	// loadConfigLocked), so false must be written out to survive a reload.
	UseGHAuth              bool                                    `json:"use_gh_for_github_token"`
	Bins                   map[string]*Binary                      `json:"bins"`
	UnresolvedTransactions map[string]*UnresolvedBinaryTransaction `json:"unresolved_transactions,omitempty"`
	Hooks                  []RunHook                               `json:"hooks,omitempty"`
}

// HookType names the lifecycle event a hook runs at.
type HookType string

const (
	PreInstall  HookType = "pre-install"
	PostInstall HookType = "post-install"
	PreUpdate   HookType = "pre-update"
	PostUpdate  HookType = "post-update"
	PreRemove   HookType = "pre-remove"
	PostRemove  HookType = "post-remove"
)

// RunHook is a command run at a lifecycle event. It is executed directly, not
// through a shell, so shell syntax only works when Command is a shell.
type RunHook struct {
	Type    HookType `json:"type"`
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
}

// RunHooks runs the configured hooks of type t in order and stops at the first
// failure. The returned error wraps the command's own error and carries its
// output.
func RunHooks(t HookType) error {
	cfgMu.Lock()
	var hooks []RunHook
	for _, hook := range cfg.Hooks {
		if hook.Type == t && hook.Command != "" {
			hooks = append(hooks, hook)
		}
	}
	cfgMu.Unlock()

	for _, hook := range hooks {
		log.Infof("Executing %s hook: %s %v", hook.Type, hook.Command, hook.Args)
		output, err := exec.Command(hook.Command, hook.Args...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("hook %s failed: %w — output: %s", hook.Command, err, output)
		}
		log.Debugf("Hook %s completed successfully", hook.Command)
	}
	return nil
}

// Install modes recorded in Binary.InstallMode.
const (
	InstallModeBinary        = "binary"
	InstallModeSystemPackage = "system-package"
)

// EffectiveInstallMode treats records written before install modes existed as
// direct binaries.
func EffectiveInstallMode(mode string) string {
	if strings.TrimSpace(mode) == "" {
		return InstallModeBinary
	}
	return mode
}

type Binary struct {
	Path        string `json:"path"`
	RemoteName  string `json:"remote_name"`
	Version     string `json:"version"`
	Hash        string `json:"hash"`
	URL         string `json:"url"`
	Provider    string `json:"provider"`
	InstallMode string `json:"install_mode,omitempty"`
	// PackageType stores the selected package artifact type for system-package
	// installs (deb, rpm, apk, flatpak, dmg, app).
	PackageType string `json:"package_type,omitempty"`
	// AppBundle stores the installed macOS app bundle name for dmg and app
	// archive installs so lifecycle commands can verify and remove the app correctly.
	AppBundle string `json:"app_bundle,omitempty"`
	// if file is installed from a package format (zip, tar, etc) store
	// the package path in config so we don't ask the user to select
	// the path again when upgrading
	PackagePath string `json:"package_path"`
	// SourceAsset stores the raw outer release asset selected for this binary.
	SourceAsset string `json:"source_asset,omitempty"`
	// SelectionIntent records the portable, version-independent choices used to
	// select a release product. SourceAsset remains provenance for the bytes
	// that were installed.
	SelectionIntent *SelectionDescriptor `json:"selection_intent,omitempty"`
	// ReleaseTagPrefix keeps the exact tag lane prefix for multi-track repos.
	ReleaseTagPrefix string `json:"release_tag_prefix,omitempty"`
	// DownloadIntegrity describes verification of the raw release artifact;
	// InstalledIntegrity describes verification of the installed file bytes.
	// Both are optional so configurations written before integrity evidence was
	// recorded continue to load unchanged.
	DownloadIntegrity  *IntegrityRecord `json:"download_integrity,omitempty"`
	InstalledIntegrity *IntegrityRecord `json:"installed_integrity,omitempty"`
	// CompletionShell is the optional shell selected on this machine for
	// automatic completion refresh. A nil value leaves automatic refresh off.
	// It is intentionally excluded from portable export and preserved when a
	// managed record is otherwise updated.
	CompletionShell *string `json:"completion_shell,omitempty"`
	// CompletionOwnership records bin-owned completion files on this machine.
	// It is intentionally excluded from portable export and preserved when a
	// managed record is otherwise updated.
	CompletionOwnership map[string]*CompletionOwnershipRecord `json:"completion_ownership,omitempty"`
	Pinned              bool                                  `json:"pinned"`
	MinAgeDays          int                                   `json:"min_age_days,omitempty"`
}

// ExpandedPath returns Path with environment variables expanded in the
// directory only: the filename is provider-derived or user-chosen and stays
// literal.
func (b *Binary) ExpandedPath() string {
	return ExpandStoredPath(b.Path)
}

// ExpandStoredPath is ExpandedPath for a stored path that is not held in a
// Binary, such as a transaction's destination.
func ExpandStoredPath(path string) string {
	dir, name := filepath.Split(path)
	return filepath.Join(os.ExpandEnv(dir), name)
}

// IsSystemPackage reports whether the record is backed by a system package
// rather than a directly installed binary.
func (b *Binary) IsSystemPackage() bool {
	return EffectiveInstallMode(b.InstallMode) == InstallModeSystemPackage
}

// Equal reports whether b and other describe the same managed install. The
// completion fields are machine-local choices that portable export and import
// never carry, so they do not distinguish records.
func (b *Binary) Equal(other *Binary) bool {
	if b == nil || other == nil {
		return b == other
	}
	x, y := *b, *other
	x.CompletionShell, x.CompletionOwnership = nil, nil
	y.CompletionShell, y.CompletionOwnership = nil, nil
	return reflect.DeepEqual(x, y)
}

// CompletionOwnershipRecord identifies a bin-owned completion file and the
// SHA-256 digest of the content bin wrote to it.
type CompletionOwnershipRecord struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// SelectionDescriptor identifies a deliberate logical product and compatible
// build without relying on a versioned release filename.
type SelectionDescriptor struct {
	LogicalProduct string           `json:"logical_product,omitempty"`
	Target         *SelectionTarget `json:"target,omitempty"`
	ArchiveMember  string           `json:"archive_member,omitempty"`
	// Variant distinguishes filename build variants such as static or gnu-2-17.
	// A non-nil empty value records the default build explicitly.
	Variant *string `json:"variant,omitempty"`
}

// SelectionTarget records the target constraints for a selected release
// product. Empty fields leave that constraint unspecified.
type SelectionTarget struct {
	OS           string `json:"os,omitempty"`
	Architecture string `json:"architecture,omitempty"`
	ABI          string `json:"abi,omitempty"`
	CPUVariant   string `json:"cpu_variant,omitempty"`
}

// IntegrityRecord is the serializable counterpart to provider integrity
// evidence. It lives in config to keep provider transport types out of the
// persistent configuration package.
type IntegrityRecord struct {
	Algorithm string `json:"algorithm"`
	Expected  string `json:"expected"`
	Observed  string `json:"observed"`
	Source    string `json:"source"`
	Scope     string `json:"scope"`
	Result    string `json:"result"`
}

// The Clone functions copy the struct and then deep-copy only its pointer,
// slice, and map fields, so a new scalar field is carried over without edits.

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	clone := *p
	return &clone
}

func CloneBinary(binary *Binary) *Binary {
	if binary == nil {
		return nil
	}

	clone := *binary
	clone.SelectionIntent = CloneSelectionDescriptor(binary.SelectionIntent)
	clone.DownloadIntegrity = clonePtr(binary.DownloadIntegrity)
	clone.InstalledIntegrity = clonePtr(binary.InstalledIntegrity)
	clone.CompletionShell = clonePtr(binary.CompletionShell)
	clone.CompletionOwnership = cloneCompletionOwnership(binary.CompletionOwnership)
	return &clone
}

func CloneCompletionShell(shell *string) *string {
	return clonePtr(shell)
}

func cloneCompletionOwnership(records map[string]*CompletionOwnershipRecord) map[string]*CompletionOwnershipRecord {
	if records == nil {
		return nil
	}

	clone := make(map[string]*CompletionOwnershipRecord, len(records))
	for shell, record := range records {
		clone[shell] = clonePtr(record)
	}
	return clone
}

func CloneSelectionDescriptor(descriptor *SelectionDescriptor) *SelectionDescriptor {
	if descriptor == nil {
		return nil
	}

	clone := *descriptor
	clone.Variant = clonePtr(descriptor.Variant)
	clone.Target = clonePtr(descriptor.Target)
	return &clone
}

func CloneIntegrityRecord(record *IntegrityRecord) *IntegrityRecord {
	return clonePtr(record)
}

// CheckAndLoad loads config.json into memory, creating it when missing. When no
// usable download directory is recorded it picks one: BIN_EXE_DIR, then the
// platform's preferred directory, then chooseDir among the writable PATH
// directories (none, if PATH offers no candidate, which leaves the choice to
// the user).
func CheckAndLoad(chooseDir func(candidates []string) (string, error)) error {
	cfgMu.Lock()
	defer cfgMu.Unlock()

	configPath, err := getConfigPath()
	if err != nil {
		return err
	}

	return withConfigLock(configPath, func() error {
		loaded, created, err := loadConfigLocked(configPath)
		if err != nil {
			return err
		}

		if loaded.DefaultPath == "" {
			if loaded.DefaultPath, err = pickDefaultPath(chooseDir); err != nil {
				return err
			}
			// A config that already exists without a default path is left
			// untouched; the choice is recomputed on the next run.
			if created {
				if err := writeConfig(configPath, loaded); err != nil {
					return err
				}
			}
		} else if err := ensureDefaultPathExists(loaded.DefaultPath); err != nil {
			log.Debugf("Cached default path %s was missing or unusable: %v", loaded.DefaultPath, err)
			if loaded.DefaultPath, err = pickDefaultPath(chooseDir); err != nil {
				return err
			}
			if err := writeConfig(configPath, loaded); err != nil {
				return err
			}
		}

		cfg = loaded
		log.Debugf("Download path set to %s", cfg.DefaultPath)
		return nil
	})
}

func Get() *config {
	return &cfg
}

// settableKeys is the set of keys `bin set-config` accepts.
var settableKeys = map[string]func(c *config, value string) error{
	"default_path": func(c *config, value string) error {
		c.DefaultPath = value
		return nil
	},
	"use_gh_for_github_token": func(c *config, value string) error {
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("invalid boolean value %q for use_gh_for_github_token", value)
		}
		c.UseGHAuth = parsed
		return nil
	},
}

func ValidKeys() []string {
	return slices.Sorted(maps.Keys(settableKeys))
}

func Set(key, value string) error {
	apply, ok := settableKeys[key]
	if !ok {
		return fmt.Errorf("%w: %s", ErrInvalidConfigKey, key)
	}
	return mutateConfig(func(current *config) error {
		return apply(current, value)
	})
}

// readOrCreateConfigFile returns the file's contents, creating an empty
// private file when it does not exist yet.
func readOrCreateConfigFile(configPath string) (data []byte, created bool, err error) {
	data, err = os.ReadFile(configPath)
	if !errors.Is(err, os.ErrNotExist) {
		return data, false, err
	}

	f, err := os.OpenFile(configPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, configFileMode)
	if err != nil {
		return nil, false, err
	}
	return nil, true, f.Close()
}

// loadConfigLocked reads config.json while the file lock is held.
func loadConfigLocked(configPath string) (config, bool, error) {
	log.Debugf("Config directory is: %s", filepath.Dir(configPath))

	data, created, err := readOrCreateConfigFile(configPath)
	if err != nil {
		return config{}, false, err
	}

	loaded, err := decodeConfig(data)
	if err != nil {
		return config{}, false, err
	}
	if err := loadTransactionJournals(configPath, &loaded); err != nil {
		return config{}, false, err
	}
	return loaded, created, nil
}

// decodeConfig parses config.json contents and applies the boundary rules every
// reader relies on: defaults for absent keys, no null records, and a valid
// default_chmod.
func decodeConfig(data []byte) (config, error) {
	// Keys absent from the file keep these defaults; an explicit value wins,
	// including use_gh_for_github_token=false. An authenticated `gh` CLI is
	// reused by default without requiring `bin set-config`.
	loaded := config{UseGHAuth: true}
	if len(bytes.TrimSpace(data)) > 0 {
		if err := json.Unmarshal(data, &loaded); err != nil {
			return config{}, err
		}
	}

	if loaded.Bins == nil {
		loaded.Bins = map[string]*Binary{}
	}
	if loaded.UnresolvedTransactions == nil {
		loaded.UnresolvedTransactions = map[string]*UnresolvedBinaryTransaction{}
	}
	// A null record carries nothing to manage; dropping it keeps every reader
	// of Bins free of nil checks. A record's path is its key, so lookups by
	// either agree.
	for key, binary := range loaded.Bins {
		switch {
		case binary == nil:
			log.Warnf("Ignoring empty record for %s in config", key)
			delete(loaded.Bins, key)
		case binary.Path == "":
			binary.Path = key
		case binary.Path != key:
			return config{}, fmt.Errorf("config entry %q has path %q; the entry key and its path must match", key, binary.Path)
		}
	}
	for path, unresolved := range loaded.UnresolvedTransactions {
		if unresolved == nil {
			delete(loaded.UnresolvedTransactions, path)
		}
	}
	if loaded.DefaultChmod == "" {
		loaded.DefaultChmod = defaultChmod
	}
	if err := loaded.validate(); err != nil {
		return config{}, err
	}
	return loaded, nil
}

// DefaultMode returns the file mode applied to installed binaries. It reports
// false when none is set, as on Windows.
func (c *config) DefaultMode() (os.FileMode, bool) {
	mode, err := strconv.ParseUint(c.DefaultChmod, 8, 32)
	if err != nil {
		return 0, false
	}
	return os.FileMode(mode), true
}

// validate rejects values that would otherwise surface later as a silently
// wrong install.
func (c *config) validate() error {
	if c.DefaultChmod == "" {
		return nil
	}
	if _, err := strconv.ParseUint(c.DefaultChmod, 8, 32); err != nil {
		return fmt.Errorf("invalid default_chmod %q: must be an octal file mode such as 0755", c.DefaultChmod)
	}
	return nil
}

// LoadExisting loads config.json for commands that only read. It never
// creates, locks, prompts or rewrites anything, and a missing file yields the
// defaults, so provider lookups see the same settings as in a full load. When
// the file cannot be read or is invalid, the defaults are installed and the
// error is returned.
func LoadExisting() error {
	cfgMu.Lock()
	defer cfgMu.Unlock()

	cfg, _ = decodeConfig(nil)
	configPath, err := getConfigPath()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(configPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	loaded, err := decodeConfig(data)
	if err != nil {
		return err
	}
	cfg = loaded
	return nil
}

// updateConfig runs fn on the current on-disk config under both the process
// mutex and the file lock, then publishes the config fn left behind as the
// in-memory copy whether or not fn failed. fn persists its own changes with
// writeConfig.
func updateConfig(fn func(configPath string, loaded *config) error) error {
	cfgMu.Lock()
	defer cfgMu.Unlock()

	configPath, err := getConfigPath()
	if err != nil {
		return err
	}

	return withConfigLock(configPath, func() error {
		loaded, _, err := loadConfigLocked(configPath)
		if err != nil {
			return err
		}
		defer func() { cfg = loaded }()
		return fn(configPath, &loaded)
	})
}

// mutateConfig applies mutate to the current on-disk config and saves the result.
func mutateConfig(mutate func(*config) error) error {
	return updateConfig(func(configPath string, loaded *config) error {
		if err := mutate(loaded); err != nil {
			return err
		}
		return writeConfig(configPath, *loaded)
	})
}

// GetBinary returns a copy of a managed record. It refuses a record with
// unresolved transaction state so lifecycle callers cannot treat either side
// of an incomplete commit as successful.
func GetBinary(path string) (*Binary, error) {
	cfgMu.Lock()
	defer cfgMu.Unlock()

	if err := checkBinaryResolved(&cfg, path); err != nil {
		return nil, err
	}
	return CloneBinary(cfg.Bins[path]), nil
}

// otherBinaries returns copies of every record except the one at path.
func otherBinaries(bins map[string]*Binary, path string) []*Binary {
	others := make([]*Binary, 0, max(len(bins)-1, 0))
	for otherPath, other := range bins {
		if otherPath != path {
			others = append(others, CloneBinary(other))
		}
	}
	return others
}

// MutateBinaryLocked reloads one managed binary while holding both config
// locks, lets mutate update its copy, and saves that copy before releasing the
// locks. The other records are read-only snapshots for conflict checks.
//
// Callers that mutate an external file and its local metadata together can use
// this to recheck current state immediately before publication. If saving fails
// after mutate has changed an external file, this function intentionally does
// not attempt to undo that external change.
func MutateBinaryLocked(path string, mutate func(configPath string, binary *Binary, others []*Binary) error) error {
	return updateConfig(func(configPath string, loaded *config) error {
		if err := checkBinaryResolved(loaded, path); err != nil {
			return err
		}

		binary := CloneBinary(loaded.Bins[path])
		if err := mutate(configPath, binary, otherBinaries(loaded.Bins, path)); err != nil {
			return err
		}
		if binary == nil || binary.Path != path {
			return errors.New("managed binary mutation changed its identity")
		}

		loaded.Bins[path] = binary
		return writeConfig(configPath, *loaded)
	})
}

// CheckBinaryResolved prevents lifecycle callers from acting on a direct
// binary whose executable/config commit needs reconciliation.
func CheckBinaryResolved(path string) error {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	return checkBinaryResolved(&cfg, path)
}

func checkBinaryResolved(current *config, path string) error {
	if _, ok := current.UnresolvedTransactions[path]; ok {
		return fmt.Errorf("%w: %s", ErrBinaryRecoveryRequired, path)
	}
	return nil
}

// UpsertBinaries adds or updates binaries in one config write. Machine-local
// completion settings already stored for a path are kept.
func UpsertBinaries(binaries ...*Binary) error {
	return mutateConfig(func(current *config) error {
		for _, b := range binaries {
			if err := checkBinaryResolved(current, b.Path); err != nil {
				return err
			}
		}
		for _, b := range binaries {
			current.Bins[b.Path] = preserveLocalCompletionSettings(current.Bins[b.Path], b)
		}
		return nil
	})
}

// MoveBinary re-keys the managed record at oldPath to newPath in one config
// write. The record keeps its other fields, machine-local completion settings
// included.
func MoveBinary(oldPath, newPath string) error {
	return mutateConfig(func(current *config) error {
		for _, p := range []string{oldPath, newPath} {
			if err := checkBinaryResolved(current, p); err != nil {
				return err
			}
		}
		binary, ok := current.Bins[oldPath]
		if !ok {
			return fmt.Errorf("%s is not managed by bin", oldPath)
		}
		if _, taken := current.Bins[newPath]; taken {
			return fmt.Errorf("%s is already managed by bin", newPath)
		}
		moved := CloneBinary(binary)
		moved.Path = newPath
		delete(current.Bins, oldPath)
		current.Bins[newPath] = moved
		return nil
	})
}

// RemoveBinariesLocked removes paths while holding the config locks. When
// beforeRemove is present, it runs for each current record before any record
// is forgotten. The callback is for best-effort cleanup; it cannot prevent
// removal. Other records are snapshots of all other current binaries, so a
// callback can make ownership checks without a concurrent config change.
func RemoveBinariesLocked(paths []string, beforeRemove func(configPath string, binary *Binary, others []*Binary)) error {
	return updateConfig(func(configPath string, current *config) error {
		for _, p := range paths {
			if err := checkBinaryResolved(current, p); err != nil {
				return err
			}
		}
		if beforeRemove != nil {
			for _, p := range paths {
				if binary, ok := current.Bins[p]; ok {
					beforeRemove(configPath, CloneBinary(binary), otherBinaries(current.Bins, p))
				}
			}
		}
		for _, p := range paths {
			delete(current.Bins, p)
		}
		return writeConfig(configPath, *current)
	})
}

func preserveLocalCompletionSettings(existing, replacement *Binary) *Binary {
	updated := CloneBinary(replacement)
	if updated.CompletionShell == nil && existing != nil {
		updated.CompletionShell = clonePtr(existing.CompletionShell)
	}
	// An empty non-nil value is a transient explicit "off" request from a
	// caller. Persist off as the absence of a local choice.
	if updated.CompletionShell != nil && *updated.CompletionShell == "" {
		updated.CompletionShell = nil
	}

	if existing == nil || len(existing.CompletionOwnership) == 0 {
		return updated
	}
	if updated.CompletionOwnership == nil {
		updated.CompletionOwnership = make(map[string]*CompletionOwnershipRecord, len(existing.CompletionOwnership))
	}
	for shell, ownership := range existing.CompletionOwnership {
		if _, exists := updated.CompletionOwnership[shell]; !exists {
			updated.CompletionOwnership[shell] = clonePtr(ownership)
		}
	}
	return updated
}

func writeConfigLocked(configPath string, current config) error {
	data, err := json.MarshalIndent(current, "", "    ")
	if err != nil {
		return err
	}
	return writeFileAtomic(configPath, append(data, '\n'))
}

// writeFileAtomic replaces path with data through a synced temporary file in
// the same directory and leaves it with configFileMode. A symlinked path, such
// as a dotfile-managed config.json, is written through so the link survives;
// atomicwriter itself refuses symlinks.
func writeFileAtomic(path string, data []byte) error {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	return atomicwriter.WriteFile(path, data, configFileMode)
}
