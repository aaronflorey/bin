package providers

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/aaronflorey/bin/pkg/assets"
)

const (
	maxChecksumManifestBytes = 2 * 1024 * 1024
	maxChecksumLineBytes     = 64 * 1024
)

var sha256Pattern = regexp.MustCompile(`^[a-fA-F0-9]{64}$`)
var bsdChecksumPattern = regexp.MustCompile(`^([[:alnum:]-]+) \((.*)\) = ([[:xdigit:]]+)$`)

var (
	errUnsupportedChecksumAlgorithm = errors.New("unsupported checksum algorithm")
	errAmbiguousChecksumBasename    = errors.New("ambiguous checksum basename")
	errInvalidSHA256Record          = errors.New("invalid SHA-256 record for target")
)

type expectedChecksum struct {
	Hash   string
	Source string
}

type checksumFailureReason string

const (
	checksumRetrievalFailure            checksumFailureReason = "retrieval"
	checksumParsingFailure              checksumFailureReason = "parsing"
	checksumUnsupportedAlgorithmFailure checksumFailureReason = "unsupported-algorithm"
	checksumMismatchFailure             checksumFailureReason = "mismatch"
)

// checksumIntegrityError preserves a failure reason across provider error
// boundaries while retaining the underlying transport, parsing, or asset error.
type checksumIntegrityError struct {
	Reason checksumFailureReason
	Err    error
}

func (e *checksumIntegrityError) Error() string {
	return fmt.Sprintf("%s: %v", e.Reason, e.Err)
}

func (e *checksumIntegrityError) Unwrap() error { return e.Err }

// checksumBindingResult is an unverified digest bound to a specific download:
// an expectation is not an integrity result until the bytes have been checked.
type checksumBindingResult struct {
	Expected *expectedChecksum
	Failure  error
}

type checksumManifestRequest struct {
	Target        string
	Candidates    []string
	Manifest      string
	HashOrder     []string
	Authoritative bool
}

func failedBinding(reason checksumFailureReason, err error) checksumBindingResult {
	return checksumBindingResult{Failure: &checksumIntegrityError{Reason: reason, Err: err}}
}

func checksumVerificationError(err error) error {
	if errors.Is(err, assets.ErrChecksumMismatch) {
		return &checksumIntegrityError{Reason: checksumMismatchFailure, Err: err}
	}
	return err
}

func checksumBindingForAsset(name string, candidates []*assets.Asset, headers map[string]string) checksumBindingResult {
	candidateNames := assetNames(candidates)
	for _, candidate := range rankedChecksumAssets(name, candidates) {
		applicable, unsupported := checksumAssetApplicability(candidate.Name, name)
		if unsupported {
			return failedBinding(checksumUnsupportedAlgorithmFailure, fmt.Errorf("checksum %q: %w", candidate.Name, errUnsupportedChecksumAlgorithm))
		}
		content, err := fetchChecksumFile(candidate.URL, headers)
		if err != nil {
			if applicable {
				return failedBinding(checksumRetrievalFailure, fmt.Errorf("checksum %q: %w", candidate.URL, err))
			}
			continue
		}
		request := checksumManifestRequest{Target: name, Candidates: candidateNames, Manifest: candidate.Name, Authoritative: applicable}
		hashOrderAssets := matchingChecksumHashOrderAssets(candidate.Name, candidates)
		mentionsTarget, err := manifestMentionsTarget(content, request, len(hashOrderAssets) > 0)
		if err != nil {
			return failedBinding(checksumParsingFailure, err)
		}
		if !applicable && !mentionsTarget {
			continue
		}
		hashOrder, failure := checksumHashOrderForManifest(candidate.Name, hashOrderAssets, headers)
		if failure != nil {
			return checksumBindingResult{Failure: failure}
		}
		request.HashOrder = hashOrder
		binding := parseChecksumManifest(content, request)
		if binding.Failure != nil || binding.Expected != nil {
			return binding
		}
	}

	return checksumBindingResult{}
}

func assetNames(candidates []*assets.Asset) []string {
	names := make([]string, len(candidates))
	for i, candidate := range candidates {
		names[i] = candidate.Name
	}
	return names
}

func isExactSHA256Sidecar(checksumName, target string) bool {
	return checksumName == target+".sha256" || checksumName == target+".sha256sum"
}

// checksumAssetApplicability identifies authoritative exact sidecars and
// sidecars of other algorithms for the target. Generic manifests are only
// potential until their content names the selected target.
func checksumAssetApplicability(checksumName, target string) (applicable, unsupported bool) {
	if isExactSHA256Sidecar(checksumName, target) {
		return true, false
	}
	if strings.HasPrefix(checksumName, target+".") && assets.IsChecksumFile(checksumName) {
		return false, true
	}
	return false, false
}

// isNamedSHA256Manifest reports whether a lowercase manifest name states
// SHA-256, which GNU records themselves do not.
func isNamedSHA256Manifest(name string) bool {
	return strings.HasSuffix(name, ".sha256") || strings.Contains(name, "sha256sum") || strings.Contains(name, "checksums.sha256")
}

// otherAlgorithmChecksumName matches a name that states a hash algorithm other
// than SHA-256 as a delimited token ("sha512sum.txt", "tool.md5").
var otherAlgorithmChecksumName = regexp.MustCompile(`(^|[^a-z0-9])(sha1|sha224|sha384|sha512|md5)(sums?)?([^a-z0-9]|$)`)

// rankedChecksumAssets returns the checksum files among candidates, with the
// exact sidecars of name first. A manifest of another hash algorithm cannot
// bind a download, so only the sidecars of name itself, which report the
// unsupported algorithm, keep such a file in the list.
func rankedChecksumAssets(name string, candidates []*assets.Asset) []*assets.Asset {
	ranked := make([]*assets.Asset, 0, len(candidates))
	for _, candidate := range candidates {
		lower := strings.ToLower(candidate.Name)
		if strings.Contains(lower, "hashes_order") || assets.IsSignatureFile(lower) || !assets.IsChecksumFile(lower) {
			continue
		}
		if !strings.HasPrefix(candidate.Name, name+".") && !strings.Contains(lower, "sha256") && otherAlgorithmChecksumName.MatchString(lower) {
			continue
		}
		ranked = append(ranked, candidate)
	}
	slices.SortStableFunc(ranked, func(a, b *assets.Asset) int {
		return cmp.Compare(exactSidecarRank(b.Name, name), exactSidecarRank(a.Name, name))
	})
	return ranked
}

func exactSidecarRank(checksumName, target string) int {
	if isExactSHA256Sidecar(checksumName, target) {
		return 1
	}
	return 0
}

func checksumHashOrderForManifest(manifest string, hashOrderAssets []*assets.Asset, headers map[string]string) ([]string, error) {
	if len(hashOrderAssets) == 0 {
		return nil, nil
	}
	if len(hashOrderAssets) > 1 {
		return nil, &checksumIntegrityError{Reason: checksumParsingFailure, Err: fmt.Errorf("multiple checksum order declarations for %q", manifest)}
	}
	candidate := hashOrderAssets[0]
	content, err := fetchChecksumFile(candidate.URL, headers)
	if err != nil {
		return nil, &checksumIntegrityError{Reason: checksumRetrievalFailure, Err: fmt.Errorf("checksum order %q: %w", candidate.URL, err)}
	}
	order, err := parseChecksumHashOrder(content)
	if err != nil {
		return nil, &checksumIntegrityError{Reason: checksumParsingFailure, Err: fmt.Errorf("checksum order %q: %w", candidate.Name, err)}
	}
	return order, nil
}

func matchingChecksumHashOrderAssets(manifest string, candidates []*assets.Asset) []*assets.Asset {
	orderName := checksumManifestStem(manifest) + "_hashes_order"
	return slices.DeleteFunc(slices.Clone(candidates), func(candidate *assets.Asset) bool {
		return checksumManifestStem(candidate.Name) != orderName
	})
}

func checksumManifestStem(name string) string {
	return strings.TrimSuffix(name, path.Ext(name))
}

func fetchChecksumFile(url string, headers map[string]string) (string, error) {
	content, err := getBounded(newProviderHTTPClient(), url, headers, maxChecksumManifestBytes)
	return string(content), err
}

// parseChecksumManifest binds request.Target to its SHA-256 in content, which
// the caller has already size-limited.
func parseChecksumManifest(content string, request checksumManifestRequest) checksumBindingResult {
	if isExactSHA256Sidecar(request.Manifest, request.Target) {
		if value := strings.TrimSpace(content); sha256Pattern.MatchString(value) {
			return checksumBindingResult{Expected: &expectedChecksum{Hash: strings.ToLower(value), Source: request.Manifest}}
		}
	}
	return parseNamedChecksumManifest(content, request)
}

func parseNamedChecksumManifest(content string, request checksumManifestRequest) checksumBindingResult {
	scanner := newChecksumScanner(content)
	var hashes []string
	for scanner.Scan() {
		line := scanner.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}
		hash, matched, err := parseChecksumRecord(line, request)
		if errors.Is(err, errUnsupportedChecksumAlgorithm) {
			return failedBinding(checksumUnsupportedAlgorithmFailure, err)
		}
		if err != nil {
			return failedBinding(checksumParsingFailure, err)
		}
		if matched {
			hashes = append(hashes, hash)
		}
	}
	if err := scanner.Err(); err != nil {
		return failedBinding(checksumParsingFailure, err)
	}
	if len(hashes) == 0 {
		if request.Authoritative {
			return failedBinding(checksumParsingFailure, errors.New("checksum sidecar has no record for target"))
		}
		return checksumBindingResult{}
	}
	if len(hashes) != 1 {
		return failedBinding(checksumParsingFailure, errors.New("duplicate checksum records for target"))
	}
	return checksumBindingResult{Expected: &expectedChecksum{Hash: hashes[0], Source: request.Manifest}}
}

func newChecksumScanner(content string) *bufio.Scanner {
	scanner := bufio.NewScanner(strings.NewReader(content))
	scanner.Buffer(make([]byte, 4096), maxChecksumLineBytes)
	return scanner
}

// splitGNURecord splits "<hash>  <name>" and "<hash> *<name>" lines.
func splitGNURecord(line string) (hash, name string, ok bool) {
	separator := strings.Index(line, "  ")
	if separator < 0 {
		separator = strings.Index(line, " *")
	}
	if separator < 0 {
		return "", "", false
	}
	return line[:separator], line[separator+2:], true
}

// checksumRecordName returns the file name a manifest line describes, or ""
// when the line is not a recognised record.
func checksumRecordName(line string, ordered bool) string {
	if match := bsdChecksumPattern.FindStringSubmatch(line); match != nil {
		return match[2]
	}
	if _, name, ok := splitGNURecord(line); ok {
		return name
	}
	if fields := strings.Fields(line); ordered && len(fields) > 0 {
		return fields[0]
	}
	return ""
}

// recordTargets reports whether a record name refers to the request target,
// failing when the name is ambiguous among the release's files.
func recordTargets(name string, request checksumManifestRequest) (bool, error) {
	if ambiguousBasename(name, request) {
		return false, errAmbiguousChecksumBasename
	}
	return recordCouldBind(name, request), nil
}

// manifestMentionsTarget reports whether any record of the manifest names the
// target, before the manifest's hash order is known.
func manifestMentionsTarget(content string, request checksumManifestRequest, ordered bool) (bool, error) {
	scanner := newChecksumScanner(content)
	for scanner.Scan() {
		line := scanner.Text()
		name := checksumRecordName(line, ordered)
		if name == "" {
			continue
		}
		if binds, err := recordTargets(name, request); binds || err != nil {
			return true, nil
		}
	}
	return false, scanner.Err()
}

func boundSHA256(hash string) (string, bool, error) {
	if !sha256Pattern.MatchString(hash) {
		return "", false, errInvalidSHA256Record
	}
	return strings.ToLower(hash), true, nil
}

func parseChecksumRecord(line string, request checksumManifestRequest) (string, bool, error) {
	if request.HashOrder != nil {
		return parseOrderedChecksumRecord(line, request)
	}
	if match := bsdChecksumPattern.FindStringSubmatch(line); match != nil {
		if binds, err := recordTargets(match[2], request); !binds || err != nil {
			return "", false, err
		}
		if normalizeHashAlgorithm(match[1]) != "sha256" {
			return "", false, errUnsupportedChecksumAlgorithm
		}
		return boundSHA256(match[3])
	}
	return parseGNUChecksumRecord(line, request)
}

func parseGNUChecksumRecord(line string, request checksumManifestRequest) (string, bool, error) {
	hash, name, ok := splitGNURecord(line)
	if !ok {
		if !request.Authoritative {
			return "", false, nil
		}
		return "", false, errors.New("unsupported checksum record format")
	}
	if binds, err := recordTargets(name, request); !binds || err != nil {
		return "", false, err
	}
	if !isExactSHA256Sidecar(request.Manifest, request.Target) && !isNamedSHA256Manifest(strings.ToLower(request.Manifest)) {
		return "", false, errUnsupportedChecksumAlgorithm
	}
	return boundSHA256(hash)
}

func parseOrderedChecksumRecord(line string, request checksumManifestRequest) (string, bool, error) {
	fields := strings.Fields(line)
	if len(fields) != len(request.HashOrder)+1 {
		if len(fields) > 0 {
			if binds, err := recordTargets(fields[0], request); binds || err != nil {
				return "", false, errors.New("invalid checksum record field count for target")
			}
		}
		return "", false, nil
	}
	if binds, err := recordTargets(fields[0], request); !binds || err != nil {
		return "", false, err
	}
	sha256Index := slices.IndexFunc(request.HashOrder, func(algorithm string) bool { return normalizeHashAlgorithm(algorithm) == "sha256" })
	if sha256Index < 0 {
		return "", false, errUnsupportedChecksumAlgorithm
	}
	return boundSHA256(fields[sha256Index+1])
}

func ambiguousBasename(recordName string, request checksumManifestRequest) bool {
	return basename(recordName) == basename(request.Target) && basenameMatchCount(recordName, request.Candidates) > 1
}

func recordCouldBind(recordName string, request checksumManifestRequest) bool {
	return recordName == request.Target || unambiguousBasename(recordName, request.Target, request.Candidates)
}

func unambiguousBasename(recordName, target string, candidates []string) bool {
	if basename(recordName) != basename(target) {
		return false
	}
	return basenameMatchCount(recordName, candidates) == 1
}

func basenameMatchCount(name string, candidates []string) int {
	base := basename(name)
	count := 0
	for _, candidate := range candidates {
		if basename(candidate) == base {
			count++
		}
	}
	return count
}

func basename(name string) string {
	if index := strings.LastIndexAny(name, "/\\"); index >= 0 {
		return name[index+1:]
	}
	return name
}

func parseChecksumHashOrder(content string) ([]string, error) {
	scanner := newChecksumScanner(content)
	var order []string
	for scanner.Scan() {
		value := strings.TrimSpace(scanner.Text())
		if value == "" {
			continue
		}
		algorithm := normalizeHashAlgorithm(value)
		if slices.Contains(order, algorithm) {
			return nil, fmt.Errorf("duplicate checksum algorithm %q", algorithm)
		}
		order = append(order, algorithm)
	}
	return order, scanner.Err()
}

func normalizeHashAlgorithm(value string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			return r
		case r >= 'A' && r <= 'Z':
			return r + 'a' - 'A'
		}
		return -1
	}, value)
}
