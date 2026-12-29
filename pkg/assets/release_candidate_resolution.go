package assets

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/aaronflorey/bin/pkg/systempackage"
)

var (
	errNoEligibleReleaseCandidate = errors.New("no eligible release candidate")
	errAmbiguousReleaseProduct    = errors.New("ambiguous release product")
	errAmbiguousReleaseVariant    = errors.New("ambiguous release variant")
	errIncompatibleReleaseTarget  = errors.New("incompatible release target")
)

// ReleaseCandidateResolutionReason identifies a release-candidate resolution
// failure for callers that need stable presentation or serialized diagnostics.
type ReleaseCandidateResolutionReason string

const (
	ReleaseCandidateNoEligible       ReleaseCandidateResolutionReason = "no_eligible_candidate"
	ReleaseCandidateAmbiguousProduct ReleaseCandidateResolutionReason = "ambiguous_product"
	ReleaseCandidateAmbiguousVariant ReleaseCandidateResolutionReason = "ambiguous_variant"
	ReleaseCandidateIncompatible     ReleaseCandidateResolutionReason = "incompatible_target"
	ReleaseCandidateInvalidSelection ReleaseCandidateResolutionReason = "invalid_selection"
)

// ReleaseCandidateResolutionError supports errors.Is as well as reason-based
// branching. Candidates are sorted candidate IDs.
type ReleaseCandidateResolutionError struct {
	Reason     ReleaseCandidateResolutionReason
	Selection  string
	Candidates []string
}

func (e *ReleaseCandidateResolutionError) Error() string {
	if e.Selection == "" {
		return string(e.Reason)
	}
	return fmt.Sprintf("%s: %s", e.Reason, e.Selection)
}

func (e *ReleaseCandidateResolutionError) Unwrap() error {
	switch e.Reason {
	case ReleaseCandidateNoEligible:
		return errNoEligibleReleaseCandidate
	case ReleaseCandidateAmbiguousProduct:
		return errAmbiguousReleaseProduct
	case ReleaseCandidateAmbiguousVariant:
		return errAmbiguousReleaseVariant
	case ReleaseCandidateIncompatible:
		return errIncompatibleReleaseTarget
	default:
		return nil
	}
}

// ReleaseTarget describes target facts independently. Values within a field
// are aliases for the same fact; repeated values never add preference.
type ReleaseTarget struct {
	OS           []string
	Architecture []string
	ABI          []string
	CPUVariant   []string
}

// ReleasePackageFormat identifies packaging independently from target facts.
// Packaging that runs only on one operating system also states it as the
// candidate's implied target.
type ReleasePackageFormat string

const systemPackageFormat ReleasePackageFormat = "system-package"

// standaloneFormats are executable packagings, other than system packages,
// that run on one operating system only.
var standaloneFormats = []struct {
	suffix string
	format ReleasePackageFormat
	os     string
}{
	{".appimage", "appimage", "linux"},
	{".exe", "windows", "windows"},
}

// packagingSuffixes end the name of an asset whose packaging is not an archive.
var packagingSuffixes = func() []string {
	suffixes := slices.Clone(systempackage.Suffixes())
	for _, format := range standaloneFormats {
		suffixes = append(suffixes, format.suffix)
	}
	return suffixes
}()

// splitPackagingSuffix separates a lowercase name from its packaging or
// archive suffix, which may be empty.
func splitPackagingSuffix(lower string) (stem, suffix string) {
	for _, candidate := range slices.Concat(packagingSuffixes, archiveSuffixes) {
		if strings.HasSuffix(lower, candidate) {
			return strings.TrimSuffix(lower, candidate), candidate
		}
	}
	return lower, ""
}

// ReleaseCandidate is a provider-independent description of one artifact.
// Product, target, ABI, CPU variant, and packaging intentionally remain
// separate so packaging can only decide between eligible equivalents.
type ReleaseCandidate struct {
	ID            string
	Product       string
	Target        ReleaseTarget
	Format        ReleasePackageFormat
	ImpliedTarget ReleaseTarget
	Variant       string
	// Kind is how the artifact installs. It ranks candidates before any
	// packaging preference, so a better kind wins whatever its format.
	Kind Kind
}

// releaseCandidateResolutionRequest describes an intended product and target.
// PackagePreferences are considered only after all compatibility checks.
type releaseCandidateResolutionRequest struct {
	// Product, when set, excludes every other product.
	Product string
	// IntendedName is the lowercase name the user is after. It only ranks:
	// candidates adding the least to it win.
	IntendedName       string
	Target             ReleaseTarget
	PackagePreferences []ReleasePackageFormat
	// KindPreferences lists the kinds best first. Only the best kind that has
	// an eligible candidate takes part in the rest of the resolution; empty
	// leaves every kind in play.
	KindPreferences []Kind
	ExplicitID      string
}

// releaseCandidateResolution is the selected candidate and every candidate that
// was equally eligible for the request.
type releaseCandidateResolution struct {
	Candidate          ReleaseCandidate
	EligibleCandidates []ReleaseCandidate
}

// resolveReleaseCandidate resolves a release artifact without provider,
// filesystem, or prompt state. An explicit selection identifies an artifact,
// but cannot bypass target or CPU-variant compatibility.
func resolveReleaseCandidate(candidates []ReleaseCandidate, request releaseCandidateResolutionRequest) (*releaseCandidateResolution, error) {
	if request.ExplicitID != "" {
		return resolveExplicitReleaseCandidate(candidates, request)
	}
	if len(candidates) == 0 {
		return nil, releaseCandidateResolutionError(ReleaseCandidateNoEligible, "", nil)
	}

	if product := canonicalProduct(request.Product); product != "" {
		candidates = slices.DeleteFunc(slices.Clone(candidates), func(c ReleaseCandidate) bool { return canonicalProduct(c.Product) != product })
		if len(candidates) == 0 {
			return nil, releaseCandidateResolutionError(ReleaseCandidateNoEligible, request.Product, nil)
		}
	}
	return selectEligibleReleaseCandidate(candidates, request)
}

func resolveExplicitReleaseCandidate(candidates []ReleaseCandidate, request releaseCandidateResolutionRequest) (*releaseCandidateResolution, error) {
	matched := make([]ReleaseCandidate, 0, 1)
	for _, candidate := range candidates {
		if candidate.ID == request.ExplicitID {
			matched = append(matched, candidate)
		}
	}
	if len(matched) != 1 {
		return nil, releaseCandidateResolutionError(ReleaseCandidateInvalidSelection, request.ExplicitID, candidateIDs(matched))
	}
	if request.Product != "" && canonicalProduct(matched[0].Product) != canonicalProduct(request.Product) {
		return nil, releaseCandidateResolutionError(ReleaseCandidateInvalidSelection, request.ExplicitID, nil)
	}
	return selectEligibleReleaseCandidate(matched, request)
}

func selectEligibleReleaseCandidate(candidates []ReleaseCandidate, request releaseCandidateResolutionRequest) (*releaseCandidateResolution, error) {
	eligible := make([]ReleaseCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		if candidateMatchesReleaseTarget(candidate, request.Target) {
			eligible = append(eligible, candidate)
		}
	}
	if len(eligible) == 0 {
		return nil, releaseCandidateResolutionError(ReleaseCandidateIncompatible, request.ExplicitID, candidateIDs(candidates))
	}
	// A candidate naming this platform beats one naming none, such as a source
	// archive.
	eligible = mostSpecific(eligible, func(candidate ReleaseCandidate) int { return min(releaseSpecificity(candidate, false), 1) })
	eligible, sameTool := preferFewestExtraTokens(eligible, request.IntendedName)
	if !sameTool {
		return nil, releaseCandidateResolutionError(ReleaseCandidateAmbiguousProduct, "", candidateIDs(eligible))
	}
	eligible = preferKind(eligible, request.KindPreferences)
	eligible = preferExactABI(eligible, request.Target.ABI)
	eligible = mostSpecific(eligible, func(candidate ReleaseCandidate) int { return releaseSpecificity(candidate, true) })
	eligible = preferExactArchitecture(eligible, request.Target.Architecture)
	if hasAmbiguousReleaseVariant(eligible) {
		return nil, releaseCandidateResolutionError(ReleaseCandidateAmbiguousVariant, "", candidateIDs(eligible))
	}
	slices.SortFunc(eligible, func(a, b ReleaseCandidate) int {
		if left, right := missingNameTokens(a.ID, request.IntendedName), missingNameTokens(b.ID, request.IntendedName); left != right {
			return left - right
		}
		if left, right := packagePreference(a.Format, request.PackagePreferences), packagePreference(b.Format, request.PackagePreferences); left != right {
			return left - right
		}
		if len(a.ID) != len(b.ID) {
			return len(a.ID) - len(b.ID)
		}
		return strings.Compare(a.ID, b.ID)
	})
	return &releaseCandidateResolution{Candidate: eligible[0], EligibleCandidates: eligible}, nil
}

// preferFewestExtraTokens keeps the candidates whose names add the fewest
// tokens to the intended name. sameTool is false when the kept candidates add
// different tokens, which makes them different tools.
func preferFewestExtraTokens(candidates []ReleaseCandidate, intendedName string) (kept []ReleaseCandidate, sameTool bool) {
	var keptTokens []string
	fewest := -1
	for _, candidate := range candidates {
		tokens := extraNameTokens(candidate.ID, intendedName)
		switch {
		case fewest < 0 || len(tokens) < fewest:
			fewest, keptTokens, sameTool = len(tokens), tokens, true
			kept = []ReleaseCandidate{candidate}
		case len(tokens) == fewest:
			sameTool = sameTool && slices.Equal(tokens, keptTokens)
			kept = append(kept, candidate)
		}
	}
	return kept, sameTool
}

// extraNameTokens returns, sorted and without repeats, the tokens of an asset
// name that state neither its version, target or packaging nor the intended
// name. "cli" is neutral: it names no separate tool.
func extraNameTokens(assetName, intendedName string) []string {
	stem, _ := splitPackagingSuffix(strings.ToLower(normalizedAssetBasename(assetName)))
	expected, _ := splitName(intendedName, "-_.")
	expected = append(expected, "cli")
	// Split at dots only after whole versions ("beta.1") are recognised.
	parts, _ := splitName(stem, "-_")
	var extra []string
	for _, part := range parts {
		if isVersionToken(part) || joinsVersionAndTarget(part) {
			continue
		}
		tokens, _ := splitName(part, nameDelimiters)
		for _, token := range tokens {
			if !isReleaseFactToken(token) && !slices.Contains(expected, token) {
				extra = append(extra, token)
			}
		}
	}
	slices.Sort(extra)
	return slices.Compact(extra)
}

// missingNameTokens counts the tokens of the intended name that an asset name
// lacks, so that the full name beats an alias of it such as "tool-cli".
func missingNameTokens(assetName, intendedName string) int {
	stem, _ := splitPackagingSuffix(strings.ToLower(normalizedAssetBasename(assetName)))
	tokens, _ := splitName(stem, nameDelimiters)
	expected, _ := splitName(intendedName, "-_.")
	return len(slices.DeleteFunc(expected, func(token string) bool { return slices.Contains(tokens, token) }))
}

// isReleaseFactToken reports whether a lowercase name token states a version
// or target rather than naming anything.
func isReleaseFactToken(token string) bool {
	return isVersionToken(token) || isPlatformToken(token) || isTripleFillerToken(token)
}

// preferKind keeps the candidates of the best-ranked kind present.
func preferKind(candidates []ReleaseCandidate, ranking []Kind) []ReleaseCandidate {
	for _, kind := range ranking {
		if best := slices.DeleteFunc(slices.Clone(candidates), func(c ReleaseCandidate) bool { return c.Kind != kind }); len(best) > 0 {
			return best
		}
	}
	return candidates
}

func preferExactABI(candidates []ReleaseCandidate, requested []string) []ReleaseCandidate {
	exact := make([]ReleaseCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		target, valid := mergedCandidateTarget(candidate)
		if valid && targetFieldMatches(target.ABI, requested, canonicalABI) {
			exact = append(exact, candidate)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	return candidates
}

// preferExactArchitecture drops the candidates that name only a revision of the
// requested architecture ("armv7" for "arm") when another candidate names the
// architecture itself: the plain name is the more specific match for a host of
// that architecture. Other aliases ("x86_64" for "amd64") are plain synonyms
// and never break a tie.
func preferExactArchitecture(candidates []ReleaseCandidate, requested []string) []ReleaseCandidate {
	if _, ok := canonicalValues(requested, canonicalArchitecture)["arm"]; !ok {
		return candidates
	}
	namesRevisionOnly := func(candidate ReleaseCandidate) bool {
		tokens, _ := splitName(strings.ToLower(normalizedAssetBasename(candidate.ID)), nameDelimiters)
		return !slices.Contains(tokens, "arm") && slices.ContainsFunc(tokens, func(token string) bool { return slices.Contains(armRevisions, token) })
	}
	plain := slices.DeleteFunc(slices.Clone(candidates), namesRevisionOnly)
	if len(plain) > 0 {
		return plain
	}
	return candidates
}

// mostSpecific keeps the items with the highest specificity.
func mostSpecific[T any](items []T, specificity func(T) int) []T {
	maximum := -1
	filtered := make([]T, 0, len(items))
	for _, item := range items {
		score := specificity(item)
		if score > maximum {
			maximum, filtered = score, filtered[:0]
		}
		if score == maximum {
			filtered = append(filtered, item)
		}
	}
	return filtered
}

// releaseSpecificity counts the distinct target facts a candidate states.
// Release selection compares every fact; compatible-asset listing compares only
// OS and architecture.
func releaseSpecificity(candidate ReleaseCandidate, allFacts bool) int {
	target, _ := mergedCandidateTarget(candidate)
	specificity := len(canonicalValues(target.OS, canonicalOS)) + len(canonicalValues(target.Architecture, canonicalArchitecture))
	if allFacts {
		specificity += len(canonicalValues(target.ABI, canonicalABI)) + len(canonicalValues(target.CPUVariant, canonicalCPUVariant))
	}
	return specificity
}

// candidateMatchesReleaseTarget reports whether a candidate can run on the
// requested target. A CPU-specific candidate never replaces a baseline target.
func candidateMatchesReleaseTarget(candidate ReleaseCandidate, requested ReleaseTarget) bool {
	target, valid := mergedCandidateTarget(candidate)
	return valid && platformFactsMatch(target, requested) && cpuVariantMatches(target.CPUVariant, requested.CPUVariant)
}

// platformFactsMatch compares the OS, architecture and ABI facts shared by
// release resolution and persisted-selection matching.
func platformFactsMatch(actual, requested ReleaseTarget) bool {
	return targetFieldMatches(actual.OS, requested.OS, canonicalOS) &&
		targetFieldMatches(actual.Architecture, requested.Architecture, canonicalArchitecture) &&
		abiMatches(actual.ABI, requested.ABI)
}

// abiMatches also lets a musl artifact run on a glibc host when the artifact
// states no other ABI.
func abiMatches(candidate, requested []string) bool {
	if targetFieldMatches(candidate, requested, canonicalABI) {
		return true
	}
	candidateValues, requestedValues := canonicalValues(candidate, canonicalABI), canonicalValues(requested, canonicalABI)
	_, candidateIsMusl := candidateValues["musl"]
	_, requestedIsGlibc := requestedValues["glibc"]
	return len(candidateValues) == 1 && len(requestedValues) == 1 && candidateIsMusl && requestedIsGlibc
}

func mergedCandidateTarget(candidate ReleaseCandidate) (ReleaseTarget, bool) {
	implied := candidate.ImpliedTarget
	if !singleTargetFact(candidate.Target.OS, canonicalOS) ||
		!singleTargetFact(candidate.Target.Architecture, canonicalArchitecture) ||
		!singleTargetFact(candidate.Target.ABI, canonicalABI) ||
		!singleTargetFact(candidate.Target.CPUVariant, canonicalCPUVariant) ||
		!singleTargetFact(implied.OS, canonicalOS) ||
		!singleTargetFact(implied.Architecture, canonicalArchitecture) ||
		!singleTargetFact(implied.ABI, canonicalABI) ||
		!singleTargetFact(implied.CPUVariant, canonicalCPUVariant) {
		return ReleaseTarget{}, false
	}
	target := ReleaseTarget{
		OS:           mergeTargetValues(candidate.Target.OS, implied.OS, canonicalOS),
		Architecture: mergeTargetValues(candidate.Target.Architecture, implied.Architecture, canonicalArchitecture),
		ABI:          mergeTargetValues(candidate.Target.ABI, implied.ABI, canonicalABI),
		CPUVariant:   mergeTargetValues(candidate.Target.CPUVariant, implied.CPUVariant, canonicalCPUVariant),
	}
	return target, targetValuesCompatible(candidate.Target.OS, implied.OS, canonicalOS) &&
		targetValuesCompatible(candidate.Target.Architecture, implied.Architecture, canonicalArchitecture) &&
		targetValuesCompatible(candidate.Target.ABI, implied.ABI, canonicalABI) &&
		targetValuesCompatible(candidate.Target.CPUVariant, implied.CPUVariant, canonicalCPUVariant)
}

// targetFieldMatches treats a missing fact on either side as "any".
func targetFieldMatches(candidate, requested []string, canonical func(string) string) bool {
	candidateValues, requestedValues := canonicalValues(candidate, canonical), canonicalValues(requested, canonical)
	if len(candidateValues) == 0 || len(requestedValues) == 0 {
		return true
	}
	return hasCommonKey(candidateValues, requestedValues)
}

func hasCommonKey(a, b map[string]struct{}) bool {
	for value := range a {
		if _, ok := b[value]; ok {
			return true
		}
	}
	return false
}

// cpuVariantMatches requires a CPU-specific candidate to be requested
// explicitly: a baseline target cannot safely use it.
func cpuVariantMatches(candidate, requested []string) bool {
	candidateValues, requestedValues := canonicalValues(candidate, canonicalCPUVariant), canonicalValues(requested, canonicalCPUVariant)
	return len(candidateValues) == 0 || hasCommonKey(candidateValues, requestedValues)
}

func hasAmbiguousReleaseVariant(candidates []ReleaseCandidate) bool {
	variants := make(map[string]struct{})
	for _, candidate := range candidates {
		target, _ := mergedCandidateTarget(candidate)
		maps.Copy(variants, canonicalValues(target.CPUVariant, canonicalCPUVariant))
	}
	return len(variants) > 1
}

func mergeTargetValues(explicit, implied []string, canonical func(string) string) []string {
	values := canonicalValues(explicit, canonical)
	maps.Copy(values, canonicalValues(implied, canonical))
	return slices.Sorted(maps.Keys(values))
}

func targetValuesCompatible(explicit, implied []string, canonical func(string) string) bool {
	if len(explicit) == 0 || len(implied) == 0 {
		return true
	}
	return targetFieldMatches(explicit, implied, canonical)
}

func singleTargetFact(values []string, canonical func(string) string) bool {
	return len(canonicalValues(values, canonical)) <= 1
}

// packagePreference ranks format by its position in preferences; formats
// that are not listed rank last.
func packagePreference(format ReleasePackageFormat, preferences []ReleasePackageFormat) int {
	if index := slices.Index(preferences, format); index >= 0 {
		return index
	}
	return len(preferences)
}

func candidateIDs(candidates []ReleaseCandidate) []string {
	ids := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		ids = append(ids, candidate.ID)
	}
	slices.Sort(ids)
	return ids
}

func releaseCandidateResolutionError(reason ReleaseCandidateResolutionReason, selection string, candidates []string) error {
	return &ReleaseCandidateResolutionError{Reason: reason, Selection: selection, Candidates: candidates}
}

func canonicalValues(values []string, canonical func(string) string) map[string]struct{} {
	result := make(map[string]struct{}, len(values))
	for _, value := range values {
		if value = canonical(value); value != "" {
			result[value] = struct{}{}
		}
	}
	return result
}

// describeReleaseCandidate derives the facts that affect release selection
// from an asset name. Transport metadata deliberately does not participate.
func describeReleaseCandidate(asset *Asset, intendedProduct string) ReleaseCandidate {
	name := normalizedAssetBasename(asset.Name)
	lower := strings.ToLower(name)
	candidate := ReleaseCandidate{ID: asset.Name, Product: releaseProduct(name)}
	if candidate.Product == "" && containsDelimitedToken(lower, canonicalProduct(intendedProduct)) {
		candidate.Product = canonicalProduct(intendedProduct)
	}

	candidate.Target = ReleaseTarget{
		OS:           namedTargetFacts(lower, osTable),
		Architecture: namedTargetFacts(lower, archTable),
		ABI:          namedTargetFacts(lower, abiTable),
		CPUVariant:   namedTargetFacts(lower, cpuVariantTable),
	}

	candidate.Kind = KindOf(asset.Name)
	candidate.Format = ReleasePackageFormat(releaseAssetFormat(lower))
	if packageOS := systempackage.FileOS(lower); packageOS != "" {
		candidate.Format = systemPackageFormat
		candidate.ImpliedTarget.OS = []string{packageOS}
	} else if i := slices.IndexFunc(standaloneFormats, func(format struct {
		suffix string
		format ReleasePackageFormat
		os     string
	}) bool {
		return strings.HasSuffix(lower, format.suffix)
	}); i >= 0 {
		candidate.Format = standaloneFormats[i].format
		candidate.ImpliedTarget.OS = []string{standaloneFormats[i].os}
	}
	if candidate.Kind == KindAppBundle {
		candidate.Format = "app-archive"
	}
	candidate.Variant = releaseBuildVariant(lower, candidate.Product)
	return candidate
}

// namedTargetFacts returns the canonical facts of every table spelling that
// name states as a token, without repeating a fact stated twice.
func namedTargetFacts(name string, table aliasTable) []string {
	tokens, _ := splitName(name, nameDelimiters)
	var facts []string
	for _, token := range table.tokens {
		if fact := table.normalize(token); slices.Contains(tokens, token) && !slices.Contains(facts, fact) {
			facts = append(facts, fact)
		}
	}
	return facts
}

// releaseBuildVariant retains build qualifiers after removing product, release
// version, packaging, and target tokens. Numeric ABI qualifiers remain intact.
func releaseBuildVariant(name, product string) string {
	name, _ = splitPackagingSuffix(name)
	parts, _ := splitName(name, "-_")
	productParts := strings.Split(product, "-")
	for len(parts) > 0 && len(productParts) > 0 && parts[0] == productParts[0] {
		parts, productParts = parts[1:], productParts[1:]
	}
	var variant []string
	targetSeen := false
	for _, part := range parts {
		// Recorded variants spell the architecture "amd64".
		part = strings.ReplaceAll(part, "x86_64", "amd64")
		if !targetSeen && joinsVersionAndTarget(part) {
			targetSeen = true
			continue
		}
		if isPlatformToken(part) || isTripleFillerToken(part) {
			targetSeen = true
			continue
		}
		if !targetSeen && isVersionToken(part) {
			continue
		}
		variant = append(variant, part)
	}
	return strings.Join(variant, "-")
}

// versionPattern matches a release version: a dotted number with an optional
// "v" ("1.2.3", "v2", "20261007"), optionally followed by a numbered prerelease
// qualifier ("2.0.0rc1"), or a numbered prerelease qualifier alone ("beta.1",
// "rc2", "nightly.20261007.2787"). A token that merely starts with a digit
// ("2fa", "3d", "7zz") is a name, and a bare "beta" is a build variant.
var versionPattern = func() *regexp.Regexp {
	const qualifier = `(?:alpha|beta|rc|preview|pre|dev|snapshot|canary|nightly)\.?\d+(?:\.\d+)*`
	return regexp.MustCompile(`^(?:v?\d+(?:\.\d+)*(?:` + qualifier + `)?|` + qualifier + `)$`)
}()

func isVersionToken(token string) bool {
	return versionPattern.MatchString(strings.ToLower(token))
}

// joinsVersionAndTarget reports whether part is a release version followed by
// target tokens, all joined with dots ("v3.9.1.linux.amd64").
func joinsVersionAndTarget(part string) bool {
	segments := strings.Split(part, ".")
	for i := 1; i < len(segments); i++ {
		if isVersionToken(strings.Join(segments[:i], ".")) && !slices.ContainsFunc(segments[i:], func(segment string) bool {
			return !isPlatformToken(segment) && !isTripleFillerToken(segment)
		}) {
			return true
		}
	}
	return false
}

func releaseProduct(name string) string {
	base, _ := splitPackagingSuffix(strings.ToLower(normalizedAssetBasename(name)))
	parts, _ := splitName(base, "-_.")
	product := make([]string, 0, len(parts))
	for _, part := range parts {
		if isPlatformToken(part) || isVersionToken(part) {
			break
		}
		product = append(product, part)
	}
	return trimProductAliases(strings.Join(product, "-"))
}

func trimProductAliases(product string) string {
	for _, alias := range []string{"-cli", "-client", "-mcp"} {
		product = strings.TrimSuffix(product, alias)
	}
	return product
}

// archiveSuffixes are the compression and archive endings, longest first.
var archiveSuffixes = []string{".tar.gz", ".tar.xz", ".tar.bz2", ".tar.zst", ".tgz", ".zip", ".gz", ".xz", ".bz2", ".zst", ".tar"}

func releaseAssetFormat(name string) string {
	name = strings.ToLower(name)
	for _, suffix := range archiveSuffixes {
		if strings.HasSuffix(name, suffix) {
			return strings.TrimPrefix(suffix, ".")
		}
	}
	return "standalone"
}
