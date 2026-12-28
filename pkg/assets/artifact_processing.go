package assets

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/aaronflorey/bin/pkg/completion"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/digest"
	"github.com/aaronflorey/bin/pkg/systempackage"
	"github.com/caarlos0/log"
)

var (
	errUnsupportedArtifactFormat = errors.New("unsupported artifact format")
	errArtifactLimitExceeded     = errors.New("artifact processing limit exceeded")
	errDuplicateArtifactMember   = errors.New("duplicate artifact member")
)

// errArchiveRootMember marks the benign archive-root marker ("." / "./") that
// some tar writers emit. It is skipped rather than treated as an unsafe path.
var errArchiveRootMember = errors.New("archive root member")

var artifactProcessingBudgets = defaultArtifactBudgets()

var errInvalidBundledCompletion = errors.New("invalid bundled completion")

// Tests replace these to exercise cleanup-error reporting.
var (
	removeArtifactDownload = os.Remove
	removeArtifactRoot     = os.RemoveAll
)

// artifactBudgets bounds every untrusted byte stream and archive layer.
type artifactBudgets struct {
	maxDownloadBytes  int64
	maxArchiveEntries int64
	maxEntryBytes     int64
	maxExpandedBytes  int64
	maxNesting        int
}

func defaultArtifactBudgets() artifactBudgets {
	return artifactBudgets{
		maxDownloadBytes:  1 << 30,
		maxArchiveEntries: 10000,
		maxEntryBytes:     384 << 20,
		maxExpandedBytes:  1 << 30,
		maxNesting:        8,
	}
}

type artifactBudgetTracker struct {
	budgets    artifactBudgets
	entries    int64
	entryBytes int64
	expanded   int64
	nesting    int
}

func newArtifactBudgetTracker(budgets artifactBudgets) *artifactBudgetTracker {
	return &artifactBudgetTracker{budgets: budgets}
}

func (t *artifactBudgetTracker) visitArchiveEntry() error {
	t.entries++
	t.entryBytes = 0
	return withinLimit("archive entries", t.entries, t.budgets.maxArchiveEntries)
}

func (t *artifactBudgetTracker) addEntryBytes(entryBytes int64) error {
	t.entryBytes += entryBytes
	if err := withinLimit("entry bytes", t.entryBytes, t.budgets.maxEntryBytes); err != nil {
		return err
	}
	t.expanded += entryBytes
	return withinLimit("expanded bytes", t.expanded, t.budgets.maxExpandedBytes)
}

func (t *artifactBudgetTracker) addPayloadLayerBytes(layerBytes, bytes int64) error {
	if err := withinLimit("entry bytes", layerBytes, t.budgets.maxEntryBytes); err != nil {
		return err
	}
	t.expanded += bytes
	return withinLimit("expanded bytes", t.expanded, t.budgets.maxExpandedBytes)
}

func (t *artifactBudgetTracker) enterArchive() error {
	t.nesting++
	return withinLimit("archive nesting", int64(t.nesting), int64(t.budgets.maxNesting))
}

func (t *artifactBudgetTracker) leaveArchive() {
	if t.nesting > 0 {
		t.nesting--
	}
}

func withinLimit(name string, value, limit int64) error {
	if value <= limit {
		return nil
	}
	return fmt.Errorf("%w: %s exceeds %d", errArtifactLimitExceeded, name, limit)
}

// entryBudgetReader counts an archive member against the entry and expanded
// budgets.
type entryBudgetReader struct {
	reader  io.Reader
	tracker *artifactBudgetTracker
}

func (r *entryBudgetReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	if n > 0 {
		if budgetErr := r.tracker.addEntryBytes(int64(n)); budgetErr != nil {
			return n, budgetErr
		}
	}
	return n, err
}

// payloadBudgetReader counts one decompressed layer against the entry and
// expanded budgets.
type payloadBudgetReader struct {
	reader     io.Reader
	tracker    *artifactBudgetTracker
	layerBytes int64
}

func (r *payloadBudgetReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	if n > 0 {
		r.layerBytes += int64(n)
		if budgetErr := r.tracker.addPayloadLayerBytes(r.layerBytes, int64(n)); budgetErr != nil {
			return n, budgetErr
		}
	}
	return n, err
}

type artifactEntryClass uint8

const (
	artifactEntryExecutable artifactEntryClass = iota
	artifactEntryCompletion
	artifactEntryIgnored
)

type artifactInventoryEntry struct {
	identity         string
	class            artifactEntryClass
	stagedPath       string
	targetCompatible bool
	runnable         bool
	archiveMember    bool
}

type artifactInventory struct {
	entries    []*artifactInventoryEntry
	identities map[string]struct{}
}

func newArtifactInventory() *artifactInventory {
	return &artifactInventory{identities: make(map[string]struct{})}
}

// scopeSeparator joins the identity of a nested archive to the identity of one
// of its members: "outer.tar!/inner/tool".
const scopeSeparator = "!/"

// add records one payload or archive entry under its normalized identity. An
// entry inside a scope is always an archive member; top-level archive members
// say so with member.
func (i *artifactInventory) add(scope, name string, class artifactEntryClass, member bool) (*artifactInventoryEntry, error) {
	identity, err := normalizeArtifactMemberIdentity(name)
	if err != nil {
		return nil, err
	}
	if scope != "" {
		identity = scope + scopeSeparator + identity
	}
	if _, exists := i.identities[identity]; exists {
		return nil, fmt.Errorf("%w: %q", errDuplicateArtifactMember, identity)
	}
	i.identities[identity] = struct{}{}
	entry := &artifactInventoryEntry{identity: identity, class: class, archiveMember: member || scope != ""}
	i.entries = append(i.entries, entry)
	return entry, nil
}

func artifactEntryScope(identity string) (scope, member string) {
	index := strings.LastIndex(identity, scopeSeparator)
	if index < 0 {
		return "", identity
	}
	return identity[:index], identity[index+len(scopeSeparator):]
}

// normalizeArtifactMemberIdentity validates an archive member name and returns
// its identity: separators unified, a trailing separator and "." components
// dropped. The archive-root marker has no identity.
func normalizeArtifactMemberIdentity(name string) (string, error) {
	// Archive writers conventionally spell directory entries with one trailing
	// separator. It is not an empty path component or a distinct identity.
	if strings.HasSuffix(name, "/") || strings.HasSuffix(name, "\\") {
		name = name[:len(name)-1]
	}
	components, err := splitMemberPath(name)
	if err != nil {
		return "", err
	}
	// "." is the archive root, not an identity-bearing component. It is benign
	// and is dropped, which also normalizes entries spelled "./name".
	components = slices.DeleteFunc(components, func(component string) bool { return component == "." })
	if len(components) == 0 {
		return "", errArchiveRootMember
	}
	identity := strings.Join(components, "/")
	if _, err := archiveMemberLeaf(identity); err != nil {
		return "", err
	}
	return identity, nil
}

func classifyArtifactEntry(name string) artifactEntryClass {
	// Completion scripts are checked first: they sit in directories that also
	// look like documentation.
	if isCompletionArtifact(name) {
		return artifactEntryCompletion
	}
	if isNonExecutableName(name) || looksLikeArchiveJunk(name) || looksLikePackageArtifact(name) {
		return artifactEntryIgnored
	}
	return artifactEntryExecutable
}

// completionDirectories name the directories that hold shell completion scripts.
var completionDirectories = []string{"autocomplete", "completions", "complete"}

func isCompletionDirectory(name string) bool {
	return slices.Contains(completionDirectories, strings.ToLower(name))
}

func isCompletionArtifact(name string) bool {
	components := strings.FieldsFunc(name, func(r rune) bool { return r == '/' || r == '\\' })
	return slices.ContainsFunc(components, isCompletionDirectory)
}

// artifactProcessingResult owns the staged inventory and final candidate. Its
// Close method is the single cleanup boundary.
type artifactProcessingResult struct {
	inventory   *artifactInventory
	final       *finalFile
	download    string
	name        string
	cleanup     func() error
	transformed bool
}

type artifactResultReader struct {
	result *artifactProcessingResult
	reader io.Reader
}

func (r *artifactResultReader) Read(p []byte) (int, error) { return r.reader.Read(p) }
func (r *artifactResultReader) Close() error               { return r.result.Close() }

func (r *artifactProcessingResult) Close() error {
	if r == nil {
		return nil
	}
	var err error
	if r.final != nil {
		if closer, ok := r.final.Source.(io.Closer); ok {
			err = closer.Close()
		}
		r.final = nil
	}
	if r.cleanup != nil {
		err = errors.Join(err, r.cleanup())
		r.cleanup = nil
	}
	return err
}

// processReleaseArtifact turns an owned download into a bounded, staged
// inventory. The returned result is its only cleanup owner.
func (f *Filter) processReleaseArtifact(name, downloadPath, downloadSHA string) (*artifactProcessingResult, error) {
	tracker := newArtifactBudgetTracker(artifactProcessingBudgets)
	root, err := os.MkdirTemp("", "bin-artifact-*")
	if err != nil {
		return nil, err
	}
	result := &artifactProcessingResult{inventory: newArtifactInventory(), download: downloadPath, name: name, cleanup: func() error {
		return errors.Join(removeArtifactDownload(downloadPath), removeArtifactRoot(root))
	}}
	session := &extraction{filter: f, root: root, download: downloadPath, tracker: tracker, inventory: result.inventory}
	err = session.collect(downloadPath, name, "")
	result.transformed = session.transformed
	if err == nil {
		result.final, err = f.selectArtifactPayload(result, downloadSHA)
	}
	if err != nil {
		return nil, errors.Join(err, result.Close())
	}
	return result, nil
}

// noRunnablePayloadError marks the failure of an artifact that holds nothing
// this host can run, as opposed to one whose wanted member could not be picked.
type noRunnablePayloadError struct{ error }

func (e noRunnablePayloadError) Unwrap() error { return e.error }

// IsNoRunnablePayload reports whether processing failed only because the
// artifact holds nothing this host can run, so another release asset may work.
func IsNoRunnablePayload(err error) bool {
	var target noRunnablePayloadError
	return errors.As(err, &target)
}

// selectArtifactPayload resolves the executable inside an inventoried artifact
// and opens it for the caller.
func (f *Filter) selectArtifactPayload(result *artifactProcessingResult, downloadSHA string) (*finalFile, error) {
	inventory := result.inventory
	if len(inventory.entries) == 0 {
		return nil, noRunnablePayloadError{fmt.Errorf("%w: %w", ErrNoCompatibleFiles, archiveMemberResolutionError(ArchiveMemberNoEligible, ""))}
	}
	recordArchiveMemberEligibility(inventory)
	if bundleName, ok := inventoryAppBundle(inventory); ok && !f.memberSelected && f.opts.allowsKind(KindAppBundle) && f.opts.allowsPackage(systempackage.TypeApp) {
		if host().OS != "darwin" {
			return nil, noRunnablePayloadError{fmt.Errorf("archive contains a macOS app bundle (%s), which is not installable on this host: %w", bundleName, ErrNoCompatibleFiles)}
		}
		file, err := os.Open(result.download)
		if err != nil {
			return nil, err
		}
		return &finalFile{Source: file, Name: result.name, Kind: KindAppBundle, DownloadSHA256: downloadSHA, InstalledSHA256: downloadSHA, UnchangedBytes: true}, nil
	}
	f.recordArchiveInventory(inventory)
	selectedEntry, err := f.resolveReleaseArchiveMember(inventory)
	if err != nil {
		f.recordArchiveFailure(err)
		if errors.Is(err, ErrNoEligibleArchiveMember) {
			err = fmt.Errorf("%w: %w", ErrNoCompatibleFiles, err)
			// A recorded member or name can also match nothing in an artifact
			// that does hold executables.
			if len(eligibleArchiveMembers(inventory)) == 0 {
				err = noRunnablePayloadError{err}
			}
		}
		return nil, err
	}
	if f.selectionIntent == nil {
		f.selectionIntent = &config.SelectionDescriptor{}
	}
	f.setArchiveSelection(selectedEntry.identity)
	// Raw and single-file compressed payload names are outer identities, not
	// archive members. Only tar/ZIP traversal establishes portable member intent.
	f.selectionIntent.ArchiveMember = ""
	if selectedEntry.archiveMember {
		f.selectionIntent.ArchiveMember = normalizeArchiveMemberForProduct(selectedEntry.identity, f.selectionIntent.LogicalProduct)
	}
	bundledCompletion, bundledCompletionName := f.selectBundledCompletion(inventory, selectedEntry)
	leaf, err := archiveMemberLeaf(selectedEntry.identity)
	if err != nil {
		return nil, err
	}
	installedSHA, err := digest.File(selectedEntry.stagedPath)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(selectedEntry.stagedPath)
	if err != nil {
		return nil, err
	}
	packagePath := ""
	if result.transformed {
		packagePath = selectedEntry.identity
	}
	return &finalFile{
		Source:                file,
		Name:                  leaf,
		PackagePath:           packagePath,
		DownloadSHA256:        downloadSHA,
		InstalledSHA256:       installedSHA,
		UnchangedBytes:        !result.transformed,
		BundledCompletion:     bundledCompletion,
		BundledCompletionName: bundledCompletionName,
	}, nil
}

func (f *Filter) selectBundledCompletion(inventory *artifactInventory, executable *artifactInventoryEntry) ([]byte, string) {
	entry, ambiguous := f.bundledCompletionEntry(inventory, executable)
	if ambiguous {
		log.Warnf("Skipping ambiguous bundled %s completion for %q", f.opts.BundledCompletionShell, f.opts.BundledCompletionCommand)
		return nil, ""
	}
	if entry == nil {
		return nil, ""
	}
	content, err := readBundledCompletion(entry.stagedPath)
	if err != nil {
		if errors.Is(err, errInvalidBundledCompletion) {
			log.Warnf("Skipping bundled completion %q: %v", entry.identity, err)
		} else {
			log.Debugf("Skipping bundled completion %q: %v", entry.identity, err)
		}
		return nil, ""
	}
	return content, entry.identity
}

func (f *Filter) bundledCompletionEntry(inventory *artifactInventory, executable *artifactInventoryEntry) (*artifactInventoryEntry, bool) {
	if f.opts.BundledCompletionShell == "" || f.opts.BundledCompletionCommand == "" {
		return nil, false
	}

	scope, _ := artifactEntryScope(executable.identity)
	var match *artifactInventoryEntry
	for _, entry := range inventory.entries {
		if !isBundledCompletionCandidate(entry, scope, f.opts.BundledCompletionShell, f.opts.BundledCompletionCommand) {
			continue
		}
		if match != nil {
			return nil, true
		}
		match = entry
	}
	return match, false
}

func isBundledCompletionCandidate(entry *artifactInventoryEntry, scope, shell, command string) bool {
	if entry.class != artifactEntryCompletion || entry.stagedPath == "" {
		return false
	}
	entryScope, member := artifactEntryScope(entry.identity)
	if entryScope != scope {
		return false
	}
	parts := strings.Split(member, "/")
	index := slices.IndexFunc(parts, isCompletionDirectory)
	return index >= 0 && completion.BundledPath(parts[index+1:], shell, command)
}

func readBundledCompletion(stagedPath string) ([]byte, error) {
	file, err := os.Open(stagedPath)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	content, err := io.ReadAll(io.LimitReader(file, completion.MaxBytes+1))
	if err != nil {
		return nil, err
	}
	if err := completion.ValidateText(content); err != nil {
		return nil, fmt.Errorf("%w: %v", errInvalidBundledCompletion, err)
	}
	return content, nil
}

// recordArchiveMemberEligibility captures runtime-dependent and staged-payload
// checks at the artifact-processing boundary. Resolution then operates only on
// this owned inventory metadata.
func recordArchiveMemberEligibility(inventory *artifactInventory) {
	for _, entry := range inventory.entries {
		if containsAppBundleComponent(entry.identity) {
			entry.targetCompatible = false
			entry.runnable = false
			continue
		}
		entry.targetCompatible = memberMatchesHost(entry.identity)
		entry.runnable = entry.stagedPath != "" && ValidateRunnablePayload(entry.stagedPath, entry.identity) == nil
	}
}

// memberMatchesHost reports whether the platform named anywhere in an archive
// member's path, such as a "tool-1.0-darwin-arm64/" directory, can be the host.
// Unlike release assets, a path that names several platforms matches when any
// one of them is the host.
func memberMatchesHost(identity string) bool {
	lower := strings.ToLower(identity)
	platform := host()
	return targetFieldMatches(namedTargetFacts(lower, osTable), []string{platform.OS}, canonicalOS) &&
		targetFieldMatches(namedTargetFacts(lower, archTable), []string{platform.Arch}, canonicalArchitecture)
}

func (f *Filter) resolveReleaseArchiveMember(inventory *artifactInventory) (*artifactInventoryEntry, error) {
	request := archiveMemberResolutionRequest{
		logicalName:       f.logicalName(f.repoName),
		explicit:          f.member,
		explicitSelection: f.memberSelected,
	}
	if f.selectedAsset == "" && f.opts.SelectionIntent == nil && f.selectionIntent != nil && f.selectionIntent.ArchiveMember == "" {
		request.selectionProduct = f.selectionIntent.LogicalProduct
	}
	if !f.opts.SkipPathCheck {
		request.packagePath = f.opts.PackagePath
	}
	if intent := f.opts.SelectionIntent; intent != nil && intent.ArchiveMember != "" {
		return resolvePersistedArchiveMemberRequest(inventory, request, intent)
	}
	entry, err := resolveArchiveMember(inventory, request)
	if !errors.Is(err, ErrAmbiguousArchiveMember) {
		return entry, err
	}

	var resolutionErr *ArchiveMemberResolutionError
	if !errors.As(err, &resolutionErr) || len(resolutionErr.Candidates) == 0 {
		return nil, err
	}
	choice, err := f.chooseMatch(resolutionErr.Candidates, resolutionErr)
	if err != nil {
		return nil, err
	}
	selected := resolutionErr.Candidates[choice]
	for _, entry := range inventory.entries {
		if entry.identity == selected {
			return entry, nil
		}
	}
	return nil, fmt.Errorf("selected file %s not found in artifact inventory", selected)
}

// resolvePersistedArchiveMemberRequest resolves the member a previous install
// recorded. An explicit selection may only confirm it, never replace it.
func resolvePersistedArchiveMemberRequest(inventory *artifactInventory, request archiveMemberResolutionRequest, intent *config.SelectionDescriptor) (*artifactInventoryEntry, error) {
	entry, err := resolvePersistedArchiveMember(inventory, intent.ArchiveMember, intent.LogicalProduct)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", persistedSelectionError(PersistedSelectionMember, intent.ArchiveMember), err)
	}
	if request.explicitSelection || request.explicit != "" {
		explicit, err := resolveExplicitArchiveMember(inventory, request.explicit)
		if err != nil {
			return nil, err
		}
		if explicit.identity != entry.identity {
			return nil, fmt.Errorf("explicit archive member conflicts with persisted member %q: %w", intent.ArchiveMember, archiveMemberResolutionError(ArchiveMemberInvalidSelection, request.explicit))
		}
	}
	return entry, nil
}

// resolvePersistedArchiveMember preserves an archive-member assertion while
// ignoring only the established versioned top-level wrapper convention.
func resolvePersistedArchiveMember(inventory *artifactInventory, member, product string) (*artifactInventoryEntry, error) {
	identity, err := normalizeArtifactMemberIdentity(member)
	if err != nil {
		return nil, err
	}
	candidates := slices.DeleteFunc(eligibleArchiveMembers(inventory), func(entry *artifactInventoryEntry) bool { return !entry.archiveMember })
	if entry, err := resolveArchiveMemberIdentity(candidates, identity, false); entry != nil || err != nil {
		return entry, err
	}
	identity = normalizeArchiveMemberForProduct(identity, product)
	var matches []*artifactInventoryEntry
	for _, entry := range candidates {
		if normalizeArchiveMemberForProduct(entry.identity, product) == identity {
			matches = append(matches, entry)
		}
	}
	if len(matches) == 0 {
		return nil, archiveMemberResolutionError(ArchiveMemberNoEligible, member)
	}
	return uniqueArchiveMember(matches, member)
}

func inventoryAppBundle(inventory *artifactInventory) (string, bool) {
	bundle := ""
	for _, entry := range inventory.entries {
		root := appBundleRoot(entry.identity)
		if root == "" {
			if isEligibleArchiveMember(entry) {
				return "", false
			}
			continue
		}
		if bundle != "" && bundle != root {
			return "", false
		}
		bundle = root
	}
	return bundle, bundle != ""
}

func appBundleRoot(identity string) string {
	root, _, _ := strings.Cut(strings.Trim(strings.ReplaceAll(identity, "\\", "/"), "/"), "/")
	if systempackage.TrimAppSuffix(root) != root {
		return root
	}
	return ""
}

func containsAppBundleComponent(identity string) bool {
	for _, component := range strings.Split(strings.ReplaceAll(identity, "\\", "/"), "/") {
		if systempackage.TrimAppSuffix(component) != component {
			return true
		}
	}
	return false
}
