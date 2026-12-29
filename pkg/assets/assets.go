package assets

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/aaronflorey/bin/pkg/binfs"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/digest"
	"github.com/aaronflorey/bin/pkg/prompt"
	"github.com/aaronflorey/bin/pkg/spinner"
	"github.com/aaronflorey/bin/pkg/systempackage"
	"github.com/caarlos0/log"
	"github.com/cheggaaa/pb/v3"
	"github.com/h2non/filetype"
	"github.com/h2non/filetype/matchers"
	"github.com/h2non/filetype/types"
)

var ErrNoCompatibleFiles = errors.New("no compatible files")
var ErrChecksumMismatch = errors.New("checksum mismatch")

type Asset struct {
	Name string
	// Some providers (like gitlab) have non-descriptive names for files,
	// so we're using this DisplayName as a helper to produce prettier
	// outputs for bin
	DisplayName string
	URL         string
}

func (g Asset) String() string {
	if g.DisplayName != "" {
		return g.DisplayName
	}
	return g.Name
}

// FilteredAsset is the release asset chosen for download.
type FilteredAsset struct {
	Name         string
	DisplayName  string
	URL          string
	ExtraHeaders map[string]string
}

func (g FilteredAsset) String() string {
	return Asset{Name: g.Name, DisplayName: g.DisplayName}.String()
}

type finalFile struct {
	Source          io.Reader
	Name            string
	Kind            Kind
	PackagePath     string
	DownloadSHA256  string
	InstalledSHA256 string
	UnchangedBytes  bool
	// BundledCompletion carries the one exact completion script requested for
	// this fetch. It is copied from the staged artifact before cleanup.
	BundledCompletion     []byte
	BundledCompletionName string
}

// removeOnClose deletes its file once it is closed.
type removeOnClose struct{ *os.File }

func (r removeOnClose) Close() error {
	return errors.Join(r.File.Close(), os.Remove(r.Name()))
}

// Filter selects and processes the release asset of one fetch. It is single
// use: it records the decisions of that fetch.
type Filter struct {
	opts *FilterOpts
	// selectedAsset and member are the two halves of opts.AutoSelect: the
	// release asset and the archive member inside it. memberSelected tells an
	// empty member apart from none.
	selectedAsset   string
	member          string
	memberSelected  bool
	repoName        string
	promptedUser    bool
	selectionIntent *config.SelectionDescriptor
	evidence        *ArtifactEvidence
}

type FilterOpts struct {
	// SkipScoring lists every asset that runs on this host instead of
	// choosing one product (--all).
	SkipScoring   bool
	SkipPathCheck bool

	// AutoSelect is a --select value: a release asset name, optionally
	// followed by ":" and an archive member ("archive.tar.gz:bin/tool").
	AutoSelect string

	// PackageName is the product or logical name recorded by a previous install.
	// It guides selection when the same one is still present, so updates keep
	// the tool they started with.
	PackageName string

	// PackagePath is the archive member recorded by a previous install. It is
	// an identity assertion for the member and a hint for the product name, so
	// updates do not prompt for the file again.
	PackagePath string

	// Kinds limits the candidates to these kinds of asset; empty allows every
	// kind. A managed install is limited to the kind it was installed as.
	Kinds []Kind

	// PreferSystemPackage ranks system packages and app bundles above
	// binaries among equally compatible candidates.
	PreferSystemPackage bool

	// PackageType restricts system package candidates to a specific type
	// (deb, rpm, apk, flatpak, dmg, app).
	PackageType string

	// NonInteractive disables all interactive prompts and fails when selection
	// remains ambiguous.
	NonInteractive bool

	// SelectionIntent constrains release and archive-member resolution using a
	// portable selection recorded by a previous managed install.
	SelectionIntent *config.SelectionDescriptor

	// BundledCompletionShell and BundledCompletionCommand request one exact
	// bundled completion script from the selected executable's archive scope.
	// Empty values leave completion discovery disabled.
	BundledCompletionShell   string
	BundledCompletionCommand string
}

// Seams replaced by tests.
var (
	selectOption  = prompt.Select
	isInteractive = prompt.IsInteractive
)

// DownloadClient fetches artifact bodies, which can be large and slow, so only
// the total transfer and the wait for response headers are time-limited. Its
// transport is cloned from the default one, which honours HTTP(S)_PROXY.
var DownloadClient = newDownloadClient()

func newDownloadClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 30 * time.Second
	return &http.Client{Timeout: 10 * time.Minute, Transport: transport}
}

// NewFilter returns a Filter for one fetch. nil opts select nothing special.
func NewFilter(opts *FilterOpts) *Filter {
	if opts == nil {
		opts = &FilterOpts{}
	}
	f := &Filter{opts: opts}
	f.selectedAsset, f.member, f.memberSelected = strings.Cut(opts.AutoSelect, ":")
	return f
}

// FilterAssets selects the release asset to install from as. A selection that
// cannot be made unambiguously is put to the user, or fails when no one can be
// asked.
func (f *Filter) FilterAssets(repoName string, as []*Asset) (result *FilteredAsset, err error) {
	defer func() { err = f.attachEvidence(err) }()

	f.repoName = repoName
	intendedProduct := f.logicalName(repoName)
	assets, err := f.resolveReleaseAssets(as, intendedProduct)
	if err != nil {
		ambiguous := errors.Is(err, errAmbiguousReleaseProduct) || errors.Is(err, errAmbiguousReleaseVariant)
		if f.opts.NonInteractive || !isInteractive() || !ambiguous {
			return nil, err
		}
		// A person can settle the ambiguity: offer every asset for this platform.
		if assets = currentTargetReleaseAssets(f.describeReleaseAssets(as, "")); len(assets) == 0 {
			return nil, err
		}
	}

	if len(assets) == 0 {
		log.Debugf("No compatible assets found for %q. Considered %d assets: %s", repoName, len(as), summarizeAssetNames(as))
		return nil, fmt.Errorf("%w: Could not find any compatible files", ErrNoCompatibleFiles)
	}
	chosen := assets[0]
	if len(assets) > 1 {
		names := make([]string, 0, len(assets))
		for _, asset := range assets {
			names = append(names, Label(asset.String()))
		}
		choice, err := f.chooseMatch(names, nil)
		if err != nil {
			return nil, err
		}
		chosen = assets[choice]
	}

	f.completeReleaseSelection(chosen.Name)
	f.selectionIntent = selectionDescriptorForCandidate(describeReleaseCandidate(&Asset{Name: chosen.Name}, intendedProduct))
	return &FilteredAsset{Name: chosen.Name, DisplayName: chosen.DisplayName, URL: chosen.URL}, nil
}

// chooseMatch picks one of several equally good matches. Both --non-interactive
// and a missing terminal fail closed, because any automatic pick would be an
// arbitrary one. cause, when given, is wrapped into the failure.
func (f *Filter) chooseMatch(labels []string, cause error) (int, error) {
	refuse := func(reason string) (int, error) {
		err := fmt.Errorf("multiple matches found%s: %s (use --select to choose one)", reason, strings.Join(labels, ", "))
		if cause != nil {
			err = fmt.Errorf("%w: %w", err, cause)
		}
		return 0, err
	}
	if f.opts.NonInteractive {
		return refuse("")
	}
	if !isInteractive() {
		return refuse(" without an interactive terminal")
	}
	f.promptedUser = true
	return selectOption("Multiple matches found, please select one:", labels)
}

// PromptedUser reports whether any choice made by f was put to the user.
func (f *Filter) PromptedUser() bool { return f.promptedUser }

func (f *Filter) SelectionIntent() *config.SelectionDescriptor {
	return config.CloneSelectionDescriptor(f.selectionIntent)
}

// CompatibleAssets returns the names of installable assets compatible with the
// current platform, without applying repository-name scoring or prompting.
func (f *Filter) CompatibleAssets(as []*Asset) []string {
	assets, err := f.resolveCompatibleReleaseAssets(as)
	if err != nil {
		log.Debugf("No compatible assets listed: %v", err)
		return nil
	}
	names := make([]string, 0, len(assets))
	for _, asset := range assets {
		names = append(names, asset.Name)
	}
	return names
}

type describedReleaseAsset struct {
	asset     *Asset
	candidate ReleaseCandidate
}

func (f *Filter) describeReleaseAssets(as []*Asset, intendedProduct string) []describedReleaseAsset {
	as = filterInstallableAssets(f.opts, as)
	// A name only has to look like an executable when there is a choice to get
	// wrong: not for a lone asset, nor when the user chooses or an earlier
	// install already did.
	admits := isSupportedExt
	if len(as) > 1 && f.selectedAsset == "" && !f.opts.SkipScoring && f.opts.SelectionIntent == nil {
		admits = hasExecutableNameShape
	}
	described := make([]describedReleaseAsset, 0, len(as))
	for _, asset := range as {
		// System packages were already matched to the requested type.
		kind, _, _ := classifyAssetForFilter(f.opts, asset.Name)
		if kind != KindBinary || admits(asset.Name) {
			candidate := describeReleaseCandidate(asset, intendedProduct)
			if kind == KindAppBundle && KindOf(asset.Name) == KindBinary {
				candidate.Kind = KindAppBundle
				candidate.ImpliedTarget.OS = []string{"darwin"}
			}
			described = append(described, describedReleaseAsset{asset: asset, candidate: candidate})
		}
	}
	return described
}

func releaseCandidates(described []describedReleaseAsset) []ReleaseCandidate {
	candidates := make([]ReleaseCandidate, 0, len(described))
	for _, asset := range described {
		candidates = append(candidates, asset.candidate)
	}
	return candidates
}

// describedByCandidateID indexes described assets by candidate ID, keeping the
// first of any repeated ID.
func describedByCandidateID(described []describedReleaseAsset) map[string]describedReleaseAsset {
	byID := make(map[string]describedReleaseAsset, len(described))
	for _, asset := range described {
		if _, exists := byID[asset.candidate.ID]; !exists {
			byID[asset.candidate.ID] = asset
		}
	}
	return byID
}

func releaseAssets(described []describedReleaseAsset) []*Asset {
	assets := make([]*Asset, 0, len(described))
	for _, asset := range described {
		assets = append(assets, asset.asset)
	}
	return assets
}

// installPackagePreferences orders equally compatible packaging, best first.
var installPackagePreferences = []ReleasePackageFormat{"app-archive", "standalone", "tar.gz", "tar.xz", "tar.zst", "gz", "zip"}

func (f *Filter) resolveReleaseAssets(as []*Asset, intendedProduct string) ([]*Asset, error) {
	explicitSelection := f.selectedAsset
	intendedName := strings.ToLower(intendedProduct)
	intendedProduct = releaseProduct(intendedProduct)
	described := f.describeReleaseAssets(as, intendedProduct)
	if explicitSelection == "" && f.opts.SkipScoring && f.opts.SelectionIntent == nil {
		return currentTargetReleaseAssets(described), nil
	}
	candidates := releaseCandidates(described)
	byID := describedByCandidateID(described)
	request := releaseCandidateResolutionRequest{
		IntendedName:       intendedName,
		Target:             host().target(),
		PackagePreferences: installPackagePreferences,
		KindPreferences:    kindRanking(f.opts.PreferSystemPackage),
	}
	if explicitSelection != "" {
		request.ExplicitID = explicitSelection
		for _, asset := range described {
			if asset.asset.String() == explicitSelection {
				request.ExplicitID = asset.candidate.ID
				break
			}
		}
	}
	resolution, err := resolvePersistedSelection(candidates, request, f.opts.SelectionIntent)
	if err != nil {
		f.recordReleaseFailure(candidates, err)
		if explicitSelection != "" {
			return nil, fmt.Errorf("selected asset %q is not compatible or is not installable: %w", explicitSelection, err)
		}
		if errors.Is(err, errAmbiguousReleaseProduct) || errors.Is(err, errAmbiguousReleaseVariant) {
			return nil, fmt.Errorf("%w (use --select to choose one)", err)
		}
		return nil, fmt.Errorf("%w: Could not find any compatible files: %w", ErrNoCompatibleFiles, err)
	}
	f.recordReleaseResolution(candidates, resolution)
	chosen := resolution.Candidate
	assets := []*Asset{byID[chosen.ID].asset}
	// Packages for different package managers are not interchangeable, so a
	// tie between them is left to the user.
	if packageType, ok := systempackage.DetectType(chosen.ID); ok {
		for _, candidate := range resolution.EligibleCandidates[1:] {
			if other, ok := systempackage.DetectType(candidate.ID); ok && other != packageType {
				assets = append(assets, byID[candidate.ID].asset)
			}
		}
	}
	return assets, nil
}

// currentTargetReleaseAssets returns the assets that can run on this host,
// ordered by name.
func currentTargetReleaseAssets(described []describedReleaseAsset) []*Asset {
	return releaseAssets(currentTargetDescribed(described))
}

func currentTargetDescribed(described []describedReleaseAsset) []describedReleaseAsset {
	target := host().target()
	compatible := slices.DeleteFunc(slices.Clone(described), func(asset describedReleaseAsset) bool {
		return !candidateMatchesReleaseTarget(asset.candidate, target)
	})
	slices.SortFunc(compatible, func(a, b describedReleaseAsset) int { return strings.Compare(a.candidate.ID, b.candidate.ID) })
	return compatible
}

func (f *Filter) resolveCompatibleReleaseAssets(as []*Asset) ([]*Asset, error) {
	if f.selectedAsset != "" {
		return f.resolveReleaseAssets(as, "")
	}
	compatible := currentTargetDescribed(f.describeReleaseAssets(as, ""))
	return releaseAssets(mostSpecific(compatible, func(asset describedReleaseAsset) int { return releaseSpecificity(asset.candidate, false) })), nil
}

func hasReleaseProduct(candidates []ReleaseCandidate, product string) bool {
	product = canonicalProduct(product)
	return slices.ContainsFunc(candidates, func(candidate ReleaseCandidate) bool {
		return canonicalProduct(candidate.Product) == product
	})
}

// usablePackageName reports whether a recorded package name can still name a
// product, rather than a metadata file or system package.
func usablePackageName(name string) bool {
	return name != "" && !looksLikeMetadataAsset(name) && !looksLikePackageArtifact(name)
}

// logicalName is the product name selection aims for: a usable recorded
// package name, else the recorded archive member's file name, else the
// repository name.
func (f *Filter) logicalName(repoName string) string {
	if usablePackageName(f.opts.PackageName) {
		return f.opts.PackageName
	}
	if f.opts.PackagePath != "" {
		return filepath.Base(f.opts.PackagePath)
	}
	return repoName
}

func normalizedAssetBasename(filename string) string {
	return path.Base(strings.ReplaceAll(filename, "\\", "/"))
}

// nameDelimiters separate the tokens of a release file name.
const nameDelimiters = "-_./\\ +"

// splitName splits name at runs of delimiter characters. seps[i] is the run
// before tokens[i]; seps has one more entry, the trailing run. "x86_64" is one
// token wherever it appears: split at its underscore it would leave the 32-bit
// alias "x86" inside a 64-bit name or "x86_64v3".
func splitName(name, delimiters string) (tokens, seps []string) {
	isDelimiter := func(i int) bool {
		return strings.IndexByte(delimiters, name[i]) >= 0 && !insideSplitArchitecture(name, i)
	}
	for i := 0; ; {
		start := i
		for i < len(name) && isDelimiter(i) {
			i++
		}
		seps = append(seps, name[start:i])
		if i == len(name) {
			return tokens, seps
		}
		start = i
		for i < len(name) && !isDelimiter(i) {
			i++
		}
		tokens = append(tokens, name[start:i])
	}
}

// insideSplitArchitecture keeps common split 64-bit spellings in one token.
// Whatever follows belongs to the same token: "x86_64v3" names no architecture.
func insideSplitArchitecture(name string, i int) bool {
	if name[i] != '_' && name[i] != '-' || !strings.HasPrefix(name[i+1:], "64") {
		return false
	}
	for _, prefix := range []string{"x86", "arm"} {
		if !strings.HasSuffix(name[:i], prefix) {
			continue
		}
		before := i - len(prefix) - 1
		if before < 0 || !isAlphaNumeric(name[before]) {
			return true
		}
	}
	return false
}

// SanitizeName removes the version and platform tokens from a release file name
// so the installed binary gets the tool's own name. A run of platform, version
// and target-triple tokens is removed when it ends the name or states an
// architecture or the given version; other runs, such as the "apple" in
// "gh-apple-notes_darwin_arm64", are part of the product. A leading run is
// removed only when it states an architecture or version and a product token
// follows ("x86_64-unknown-linux-gnu-rmz"), and the packaging extension is left
// alone. A name without tokens is returned unchanged; otherwise the result is
// lowercase.
func SanitizeName(name, version string) string {
	stem, extension := splitPackagingSuffix(strings.ToLower(name))
	tokens, seps := splitName(stem, "-_.")
	if len(tokens) == 0 {
		return name
	}
	versionTokens := markedVersionTokens(tokens, version)
	dotted := dottedNumberTokens(tokens, seps)

	var kept strings.Builder
	keep := func(i int) {
		if kept.Len() > 0 {
			kept.WriteString(seps[i])
		}
		kept.WriteString(tokens[i])
	}
	droppable := func(i int) bool {
		return versionTokens[i] || dotted[i] || isPlatformToken(tokens[i]) || isTripleFillerToken(tokens[i])
	}
	for i := 0; i < len(tokens); {
		if !droppable(i) {
			keep(i)
			i++
			continue
		}
		end := i
		hasFact, statesTarget := false, false
		for ; end < len(tokens) && droppable(end); end++ {
			hasFact = hasFact || !isTripleFillerToken(tokens[end])
			statesTarget = statesTarget || versionTokens[end] || archTable.knows(tokens[end])
		}
		leading := i == 0 && (end == len(tokens) || !statesTarget)
		if leading || !hasFact || (end < len(tokens) && !statesTarget) {
			for ; i < end; i++ {
				keep(i)
			}
			continue
		}
		i = end
	}
	return kept.String() + extension
}

// dottedNumberTokens flags the tokens of dotted numeric versions ("1.2.3",
// "v2.0"). A product token that merely starts with a digit ("2fa") or a lone
// number is not one.
func dottedNumberTokens(tokens, seps []string) []bool {
	flagged := make([]bool, len(tokens))
	for i := 0; i+1 < len(tokens); i++ {
		if seps[i+1] == "." && isAllDigits(strings.TrimPrefix(tokens[i], "v")) && isAllDigits(tokens[i+1]) {
			flagged[i], flagged[i+1] = true, true
		}
	}
	return flagged
}

// markedVersionTokens flags the tokens that spell version, with or without a
// leading "v".
func markedVersionTokens(tokens []string, version string) []bool {
	marked := make([]bool, len(tokens))
	want, _ := splitName(strings.TrimPrefix(strings.ToLower(version), "v"), "-_.")
	if len(want) == 0 {
		return marked
	}
	for i := range tokens {
		if i+len(want) > len(tokens) || tokens[i] != want[0] && tokens[i] != "v"+want[0] {
			continue
		}
		if slices.Equal(tokens[i+1:i+len(want)], want[1:]) {
			for j := i; j < i+len(want); j++ {
				marked[j] = true
			}
		}
	}
	return marked
}

// splitMemberPath splits an archive member name on both separators. It rejects
// absolute and drive-prefixed names, empty components, "..", and NUL.
func splitMemberPath(name string) ([]string, error) {
	invalid := fmt.Errorf("invalid archive member %q", name)
	if name == "" || strings.HasPrefix(name, "/") || strings.HasPrefix(name, "\\") || filepath.IsAbs(name) || binfs.HasWindowsDrivePrefix(name) {
		return nil, invalid
	}
	components := strings.FieldsFunc(name, func(r rune) bool { return r == '/' || r == '\\' })
	if len(components) == 0 || len(components) != strings.Count(name, "/")+strings.Count(name, "\\")+1 {
		return nil, invalid
	}
	if slices.ContainsFunc(components, func(component string) bool {
		return component == ".." || strings.IndexByte(component, 0) >= 0 || binfs.HasWindowsDrivePrefix(component)
	}) {
		return nil, invalid
	}
	return components, nil
}

// archiveMemberLeaf returns the portable filename a member is installed as.
func archiveMemberLeaf(name string) (string, error) {
	components, err := splitMemberPath(name)
	if err != nil || slices.Contains(components, ".") {
		return "", fmt.Errorf("invalid archive member %q", name)
	}
	leaf := components[len(components)-1]
	if err := binfs.ValidatePortableName(leaf); err != nil {
		return "", fmt.Errorf("invalid archive member %q: %w", name, err)
	}
	return leaf, nil
}

// ProcessURL downloads the chosen asset and unpacks the executable it carries.
// A non-empty archiveSHA must match the downloaded bytes.
func (f *Filter) ProcessURL(gf *FilteredAsset, archiveSHA string) (*finalFile, error) {
	if err := validateProcessArtifactName(gf.Name); err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodGet, gf.URL, nil)
	if err != nil {
		return nil, err
	}
	for name, value := range gf.ExtraHeaders {
		req.Header.Add(name, value)
	}
	log.Debugf("Checking binary from %s", gf.URL)
	res, err := DownloadClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	if res.StatusCode > 299 || res.StatusCode < 200 {
		return nil, fmt.Errorf("%d response when checking binary from %s", res.StatusCode, gf.URL)
	}

	log.Infof("Starting download of %s", gf.URL)
	return f.ProcessReader(gf.Name, res.ContentLength, res.Body, archiveSHA)
}

// ProcessReader processes an already-open artifact stream. The caller retains
// ownership of reader; the returned source owns all temporary artifact files.
func (f *Filter) ProcessReader(name string, contentLength int64, reader io.Reader, archiveSHA string) (out *finalFile, err error) {
	defer func() { err = f.attachEvidence(err) }()

	if err := validateProcessArtifactName(name); err != nil {
		return nil, err
	}

	limit := artifactProcessingBudgets.maxDownloadBytes
	if contentLength > limit {
		return nil, downloadLimitError(limit)
	}
	tempPath, downloadSHA, err := stageDownload(reader, contentLength, limit)
	if err != nil {
		return nil, err
	}
	handedOver := false
	defer func() {
		if !handedOver {
			_ = os.Remove(tempPath)
		}
	}()

	if archiveSHA != "" && !digest.Matches(downloadSHA, archiveSHA) {
		return nil, fmt.Errorf("sha256 mismatch: %w for %s: expected %s, got %s", ErrChecksumMismatch, name, archiveSHA, downloadSHA)
	}
	kind, _, _ := classifyAssetForFilter(f.opts, name)
	if kind == KindAppBundle && f.memberSelected {
		return nil, fmt.Errorf("an app bundle cannot be installed as a selected archive member: %w", ErrNoCompatibleFiles)
	}
	if kind != KindBinary {
		// The package manager reads the payload as downloaded, whatever its
		// framing: an Alpine .apk is concatenated gzip members, not an archive.
		file, err := os.Open(tempPath)
		if err != nil {
			return nil, err
		}
		handedOver = true
		final := &finalFile{Source: removeOnClose{file}, Name: name, Kind: kind, DownloadSHA256: downloadSHA, InstalledSHA256: downloadSHA, UnchangedBytes: true}
		f.recordProcessingIntegrity(final)
		return final, nil
	}

	result, err := f.processReleaseArtifact(name, tempPath, downloadSHA)
	if err != nil {
		return nil, err
	}
	handedOver = true
	final := *result.final
	if final.Kind == "" {
		final.Kind = KindBinary
	}
	final.Source = &artifactResultReader{result: result, reader: result.final.Source}
	f.recordProcessingIntegrity(&final)
	return &final, nil
}

func downloadLimitError(limit int64) error {
	return fmt.Errorf("%w: download bytes exceeds %d", errArtifactLimitExceeded, limit)
}

// stageDownload writes reader to a temporary file, rejecting more than limit
// bytes, and returns the file's path and SHA-256.
func stageDownload(reader io.Reader, contentLength, limit int64) (path, sha string, err error) {
	file, err := os.CreateTemp("", "bin-download-*")
	if err != nil {
		return "", "", err
	}
	path = file.Name()
	defer func() {
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			_ = os.Remove(path)
		}
	}()

	progress, finish := trackProgress(reader, contentLength)
	defer finish()
	limited := &io.LimitedReader{R: progress, N: limit + 1}
	sha, err = digest.Reader(io.TeeReader(limited, file))
	if err != nil {
		return "", "", err
	}
	if limited.N <= 0 {
		return "", "", downloadLimitError(limit)
	}
	return path, sha, nil
}

// trackProgress shows download progress on stderr when the spinner can. The
// bar draws through the spinner's writer, which stops the spinner first so
// the two never overlap.
func trackProgress(r io.Reader, total int64) (io.Reader, func()) {
	if !spinner.Enabled() {
		return r, func() {}
	}
	bar := pb.New64(total).SetTemplate(pb.Full).Set(pb.Terminal, true).SetWriter(spinner.Writer(os.Stderr)).Start()
	return bar.NewProxyReader(r), func() { bar.Finish() }
}

func validateProcessArtifactName(name string) error {
	if isNonExecutableName(name) {
		return fmt.Errorf("%w: %s is not an installable executable asset", ErrNoCompatibleFiles, name)
	}
	return nil
}

// isSupportedExt reports whether a release asset's extension can name an
// installable payload. Extensions the file-type registry knows as documents,
// media or other non-executable formats are rejected. Which assets run on this
// host is decided by release resolution, so ".exe" is accepted here.
func isSupportedExt(filename string) bool {
	filename = normalizedAssetBasename(filename)
	if looksLikeLibrary(filename) {
		log.Debugf("Filename %s is a library, not an executable asset", filename)
		return false
	}

	ext := strings.TrimPrefix(filepath.Ext(filename), ".")
	if ext == "" {
		return true
	}
	switch filetype.GetType(ext) {
	case types.Unknown, matchers.TypeGz, matchers.TypeZip, matchers.TypeXz, matchers.TypeTar, matchers.TypeBz2, matchers.TypeZstd, matchers.TypeExe:
		return true
	default:
		log.Debugf("Filename %s doesn't have a supported extension", filename)
		return false
	}
}

// hasExecutableNameShape reports whether a name looks like an executable or
// its packaging: a packaging or archive suffix, no extension, or a final dot
// that belongs to a version or target ("tool-1.2.3", "tool-1.2.3-linux-amd64",
// "tool.x86_64-unknown-linux-gnu") rather than starting an extension.
func hasExecutableNameShape(filename string) bool {
	lower := strings.ToLower(normalizedAssetBasename(filename))
	if looksLikeLibrary(lower) {
		return false
	}
	if _, suffix := splitPackagingSuffix(lower); suffix != "" {
		return true
	}
	ext := filepath.Ext(lower)
	if ext == "" || strings.ContainsAny(ext, "-_") || host().isWindows() && (ext == ".bat" || ext == ".cmd") {
		return true
	}
	return isReleaseFactToken(ext[1:])
}

const maxSummaryEntries = 50

// summarizeAssetNames renders a capped, sorted list of asset names for
// diagnostics.
func summarizeAssetNames(as []*Asset) string {
	names := make([]string, 0, len(as))
	for _, a := range as {
		names = append(names, a.String())
	}
	if len(names) == 0 {
		return "(none)"
	}
	slices.Sort(names)
	if len(names) > maxSummaryEntries {
		return fmt.Sprintf("[%s, ...and %d more]", strings.Join(names[:maxSummaryEntries], ", "), len(names)-maxSummaryEntries)
	}
	return "[" + strings.Join(names, ", ") + "]"
}
