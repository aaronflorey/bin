package providers

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aaronflorey/bin/pkg/assets"
)

func TestParseSHA256ChecksumMatchesFileName(t *testing.T) {
	content := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa  tool-darwin-arm64\n"
	expected := parseSHA256Checksum(content, "tool-darwin-arm64", "checksums.sha256", nil)
	if expected == nil || expected.Hash != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
		t.Fatalf("unexpected hash: %#v", expected)
	}
}

func TestParseSHA256ChecksumSingleHashFallback(t *testing.T) {
	content := "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB\n"
	expected := parseSHA256Checksum(content, "tool", "tool.sha256sum", nil)
	if expected == nil || expected.Hash != "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" {
		t.Fatalf("unexpected hash: %#v", expected)
	}
}

func TestParseSHA256ChecksumUsesHashOrder(t *testing.T) {
	content := "tool deadbeef 2222222222222222222222222222222222222222222222222222222222222222\n"
	hashOrder := []string{"crc32", "sha256"}
	expected := parseSHA256Checksum(content, "tool", "checksums.txt", hashOrder)
	if expected == nil || expected.Hash != "2222222222222222222222222222222222222222222222222222222222222222" {
		t.Fatalf("unexpected hash: %#v", expected)
	}
}

func TestParseSHA256ChecksumMatchesExactFileName(t *testing.T) {
	content := "tool.tar.gz aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n" +
		"tool bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb\n"
	expected := parseSHA256Checksum(content, "tool", "checksums.txt", []string{"sha256"})
	if expected == nil || expected.Hash != "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" {
		t.Fatalf("unexpected hash: %#v", expected)
	}
}

func TestParseSHA256ChecksumIgnoresUnrelatedSingleHashFile(t *testing.T) {
	content := "CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCC\n"
	expected := parseSHA256Checksum(content, "tool.tar.gz", "other-tool.sha256sum", nil)
	if expected != nil {
		t.Fatalf("unexpected hash: %#v", expected)
	}
}

func TestParseSHA256ChecksumDoesNotTreatStemMatchAsFinalBinaryHash(t *testing.T) {
	content := "DDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDD\n"
	expected := parseSHA256Checksum(content, "tool.tar.gz", "tool.sha256sum", nil)
	if expected != nil {
		t.Fatalf("unexpected hash: %#v", expected)
	}
}

func TestRankedChecksumAssets(t *testing.T) {
	candidates := []*assets.Asset{
		{Name: "checksums.txt", URL: "https://example.com/checksums.txt"},
		{Name: "tool.sha256", URL: "https://example.com/tool.sha256"},
		{Name: "tool.sha256sum", URL: "https://example.com/tool.sha256sum"},
		{Name: "checksums_hashes_order", URL: "https://example.com/checksums_hashes_order"},
	}

	ranked := rankedChecksumAssets("tool", candidates)
	if len(ranked) != 3 {
		t.Fatalf("unexpected ranked asset count: %d", len(ranked))
	}
	if ranked[0].Name != "tool.sha256" && ranked[0].Name != "tool.sha256sum" {
		t.Fatalf("unexpected top-ranked asset: %s", ranked[0].Name)
	}
}

func TestRankedChecksumAssetsSkipsMetadataSidecars(t *testing.T) {
	candidates := []*assets.Asset{
		{Name: "trivy_0.70.0_checksums.txt.sigstore.json", URL: "https://example.com/checksums.sigstore.json"},
		{Name: "trivy_0.70.0_checksums.txt", URL: "https://example.com/checksums.txt"},
		{Name: "trivy_0.70.0_Linux-64bit.rpm", URL: "https://example.com/trivy.rpm"},
	}

	ranked := rankedChecksumAssets("trivy_0.70.0_Linux-64bit.tar.gz", candidates)
	if len(ranked) != 1 {
		t.Fatalf("unexpected ranked asset count: %d", len(ranked))
	}
	if ranked[0].Name != "trivy_0.70.0_checksums.txt" {
		t.Fatalf("unexpected ranked asset: %s", ranked[0].Name)
	}
}

func TestRankedChecksumAssetsDoesNotAssociateArchiveStem(t *testing.T) {
	candidates := []*assets.Asset{
		{Name: "other.sha256sum", URL: "https://example.com/other.sha256sum"},
		{Name: "zellij-x86_64-unknown-linux-musl.sha256sum", URL: "https://example.com/zellij.sha256sum"},
	}

	ranked := rankedChecksumAssets("zellij-x86_64-unknown-linux-musl.tar.gz", candidates)
	if len(ranked) != 2 {
		t.Fatalf("unexpected ranked asset count: %d", len(ranked))
	}
	if ranked[0].Name != "other.sha256sum" {
		t.Fatalf("archive stem changed ranking: %s", ranked[0].Name)
	}
}

func TestParseChecksumHashOrder(t *testing.T) {
	content := "CRC32\nSHA1\nSHA-256\n"
	order, err := parseChecksumHashOrder(content)
	if err != nil || len(order) != 3 {
		t.Fatalf("unexpected order length: %d", len(order))
	}
	if order[2] != "sha256" {
		t.Fatalf("unexpected normalized value: %q", order[2])
	}
}

func TestParseChecksumHashOrderRejectsDuplicateAlgorithms(t *testing.T) {
	if _, err := parseChecksumHashOrder("SHA256\nsha-256\n"); err == nil {
		t.Fatal("expected duplicate algorithm error")
	}
}

func TestParseChecksumManifestSupportsGNUAndBSDExactPaths(t *testing.T) {
	hash := strings.Repeat("a", 64)
	for _, test := range []struct{ name, content string }{
		{"checksums.sha256", hash + "  dist/Tool.tar.gz\n"},
		{"checksums.txt", "SHA256 (dist/Tool.tar.gz) = " + hash + "\n"},
	} {
		outcome := parseManifestWithTargetCandidate(test.content, checksumManifestRequest{Target: "dist/Tool.tar.gz", Manifest: test.name})
		if outcome.Expected == nil || outcome.Expected.Hash != hash {
			t.Fatalf("unexpected outcome: %#v", outcome)
		}
	}
}

func TestParseChecksumManifestDoesNotFoldPathOrFilenameCase(t *testing.T) {
	hash := strings.Repeat("a", 64)
	for _, target := range []string{"dist/tool.tar.gz"} {
		outcome := parseManifestWithTargetCandidate(hash+"  dist/Tool.tar.gz\n", checksumManifestRequest{Target: target, Manifest: "checksums.sha256"})
		if outcome.Expected != nil || outcome.Failure != nil {
			t.Fatalf("unexpected outcome for %q: %#v", target, outcome)
		}
	}
}

func TestParseChecksumManifestSupportsDeclaredHashOrder(t *testing.T) {
	hash := strings.Repeat("b", 64)
	outcome := parseManifestWithTargetCandidate("tool deadbeef "+hash+"\n", checksumManifestRequest{
		Target: "tool", Manifest: "checksums.txt", HashOrder: []string{"crc32", "sha256"},
	})
	if outcome.Expected == nil || outcome.Expected.Hash != hash {
		t.Fatalf("unexpected outcome: %#v", outcome)
	}
}

func TestParseChecksumManifestBareDigestRequiresExactSidecar(t *testing.T) {
	hash := strings.Repeat("c", 64)
	for _, checksumName := range []string{"other.sha256", "tool.sha256", "tool.tar.gz.sha256"} {
		outcome := parseManifestWithTargetCandidate(hash, checksumManifestRequest{Target: "tool.tar.gz", Manifest: checksumName})
		want := checksumName == "tool.tar.gz.sha256"
		if (outcome.Expected != nil) != want {
			t.Fatalf("unexpected outcome for %q: %#v", checksumName, outcome)
		}
	}
}

func TestParseChecksumManifestExactSidecarAcceptsGNUTargetRecord(t *testing.T) {
	hash := strings.Repeat("c", 64)
	outcome := parseManifestWithTargetCandidate(hash+"  tool.tar.gz\n", checksumManifestRequest{
		Target: "tool.tar.gz", Manifest: "tool.tar.gz.sha256", Authoritative: true,
	})
	if outcome.Failure != nil || outcome.Expected == nil || outcome.Expected.Hash != hash {
		t.Fatalf("unexpected binding: %#v", outcome)
	}
}

func TestParseChecksumManifestRequiresExplicitGNUAlgorithm(t *testing.T) {
	hash := strings.Repeat("c", 64)
	outcome := parseManifestWithTargetCandidate(hash+"  tool\n", checksumManifestRequest{Target: "tool", Manifest: "checksums.txt"})
	if failureReason(outcome) != checksumUnsupportedAlgorithmFailure {
		t.Fatalf("unexpected binding: %#v", outcome)
	}
}

func TestParseChecksumManifestRejectsDuplicateAndMalformedTargetRecords(t *testing.T) {
	hash := strings.Repeat("d", 64)
	for _, content := range []string{hash + "  tool\n" + hash + "  tool\n", hash + "  tool\n" + strings.Repeat("e", 64) + "  tool\n", "not-a-hash  tool\n"} {
		outcome := parseManifestWithTargetCandidate(content, checksumManifestRequest{Target: "tool", Manifest: "checksums.sha256"})
		if failureReason(outcome) != checksumParsingFailure {
			t.Fatalf("unexpected outcome: %#v", outcome)
		}
	}
}

func TestParseChecksumManifestAllowsUnambiguousBasename(t *testing.T) {
	hash := strings.Repeat("e", 64)
	outcome := parseManifestWithTargetCandidate(hash+"  release/tool\n", checksumManifestRequest{
		Target: "linux/tool", Candidates: []string{"linux/tool", "darwin/other"}, Manifest: "checksums.sha256",
	})
	if outcome.Expected == nil || outcome.Expected.Hash != hash {
		t.Fatalf("unexpected outcome: %#v", outcome)
	}
}

func TestParseChecksumManifestRejectsAmbiguousBasename(t *testing.T) {
	hash := strings.Repeat("e", 64)
	outcome := parseManifestWithTargetCandidate(hash+"  tool\n", checksumManifestRequest{
		Target: "linux/tool", Candidates: []string{"linux/tool", "darwin/tool"}, Manifest: "checksums.sha256",
	})
	if failureReason(outcome) != checksumParsingFailure {
		t.Fatalf("unexpected outcome: %#v", outcome)
	}
}

func TestParseChecksumManifestRejectsMalformedApplicableHashOrderRows(t *testing.T) {
	for _, target := range []string{"tool", "linux/tool"} {
		outcome := parseManifestWithTargetCandidate(target+" deadbeef\n", checksumManifestRequest{
			Target: target, Candidates: []string{target}, Manifest: "checksums.txt", HashOrder: []string{"crc32", "sha256"},
		})
		if failureReason(outcome) != checksumParsingFailure {
			t.Fatalf("unexpected binding for %q: %#v", target, outcome)
		}
	}
}

func TestChecksumHashOrderBindsToMatchingManifestAndRejectsMultipleDeclarations(t *testing.T) {
	hash := strings.Repeat("e", 64)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest":
			_, _ = w.Write([]byte("tool deadbeef " + hash + "\n"))
		case "/order":
			_, _ = w.Write([]byte("crc32\nsha256\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	binding := checksumBindingForAsset("tool", []*assets.Asset{
		{Name: "checksums.txt", URL: server.URL + "/manifest"},
		{Name: "checksums_hashes_order", URL: server.URL + "/order"},
		{Name: "other_hashes_order", URL: "://unrelated"},
	}, nil)
	if binding.Failure != nil || binding.Expected == nil || binding.Expected.Hash != hash {
		t.Fatalf("unexpected binding: %#v", binding)
	}

	binding = checksumBindingForAsset("tool", []*assets.Asset{
		{Name: "checksums.txt", URL: server.URL + "/manifest"},
		{Name: "checksums_hashes_order", URL: server.URL + "/order"},
		{Name: "checksums_hashes_order.backup", URL: server.URL + "/order"},
	}, nil)
	if failureReason(binding) != checksumParsingFailure {
		t.Fatalf("unexpected binding: %#v", binding)
	}
}

func TestChecksumHashOrderAssociationIsCaseSensitive(t *testing.T) {
	hash := strings.Repeat("e", 64)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest":
			_, _ = w.Write([]byte("SHA256 (tool) = " + hash + "\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	binding := checksumBindingForAsset("tool", []*assets.Asset{
		{Name: "Checksums.txt", URL: server.URL + "/manifest"},
		{Name: "checksums_hashes_order", URL: "://must-not-be-fetched"},
	}, nil)
	if binding.Failure != nil || binding.Expected == nil || binding.Expected.Hash != hash {
		t.Fatalf("unexpected binding: %#v", binding)
	}
}

func TestChecksumBindingSkipsUnrelatedGenericManifestsAndContinues(t *testing.T) {
	hash := strings.Repeat("a", 64)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/unavailable":
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		case "/unrelated":
			_, _ = w.Write([]byte("# release notes\nnot a checksum\nSHA512 (other) = deadbeef\n"))
		case "/valid":
			_, _ = w.Write([]byte(hash + "  tool\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	binding := checksumBindingForAsset("tool", []*assets.Asset{
		{Name: "checksums.txt", URL: server.URL + "/unavailable"},
		{Name: "release-checksums.txt", URL: server.URL + "/unrelated"},
		{Name: "checksums.sha256", URL: server.URL + "/valid"},
	}, nil)
	if binding.Failure != nil || binding.Expected == nil || binding.Expected.Hash != hash {
		t.Fatalf("unexpected binding: %#v", binding)
	}
}

func TestChecksumBindingIgnoresUnrelatedMixedRecordsBeforeTargetBSDRecord(t *testing.T) {
	hash := strings.Repeat("b", 64)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Join([]string{
			strings.Repeat("a", 64) + "  other",
			"release notes are not checksums",
			"SHA512 (another) = deadbeef",
			"SHA256 (tool) = " + hash,
		}, "\n")))
	}))
	defer server.Close()
	binding := checksumBindingForAsset("tool", []*assets.Asset{{Name: "checksums.txt", URL: server.URL}}, nil)
	if binding.Failure != nil || binding.Expected == nil || binding.Expected.Hash != hash {
		t.Fatalf("unexpected binding: %#v", binding)
	}
}

func TestChecksumBindingReportsGenericManifestScanFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", maxChecksumLineBytes+1)))
	}))
	defer server.Close()
	binding := checksumBindingForAsset("tool", []*assets.Asset{{Name: "checksums.txt", URL: server.URL}}, nil)
	if failureReason(binding) != checksumParsingFailure {
		t.Fatalf("unexpected binding: %#v", binding)
	}
}

func TestParseChecksumManifestReportsUnsupportedAndOversizedInput(t *testing.T) {
	unsupported := checksumBindingForAsset("tool", []*assets.Asset{{Name: "tool.sha512", URL: "://never-fetched"}}, nil)
	if failureReason(unsupported) != checksumUnsupportedAlgorithmFailure {
		t.Fatalf("unexpected unsupported outcome: %#v", unsupported)
	}
	overlong := parseManifestWithTargetCandidate(strings.Repeat("x", maxChecksumLineBytes+1), checksumManifestRequest{Target: "tool", Manifest: "checksums.txt"})
	if failureReason(overlong) != checksumParsingFailure {
		t.Fatalf("unexpected oversized outcome: %#v", overlong)
	}
	bsdUnsupported := parseManifestWithTargetCandidate("SHA512 (tool) = deadbeef\n", checksumManifestRequest{Target: "tool", Manifest: "checksums.txt"})
	if failureReason(bsdUnsupported) != checksumUnsupportedAlgorithmFailure {
		t.Fatalf("unexpected BSD outcome: %#v", bsdUnsupported)
	}
}

func TestChecksumBindingIgnoresManifestsOfOtherAlgorithms(t *testing.T) {
	hash := strings.Repeat("a", 64)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sha256":
			_, _ = w.Write([]byte(hash + "  talosctl-linux-amd64\n"))
		default:
			t.Errorf("fetched %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	sha256 := &assets.Asset{Name: "sha256sum.txt", URL: server.URL + "/sha256"}
	sha512 := &assets.Asset{Name: "sha512sum.txt", URL: server.URL + "/sha512"}
	binary := &assets.Asset{Name: "talosctl-linux-amd64", URL: server.URL + "/binary"}

	for name, candidates := range map[string][]*assets.Asset{
		"sha512 first": {binary, sha512, sha256},
		"sha256 first": {binary, sha256, sha512},
	} {
		binding := checksumBindingForAsset(binary.Name, candidates, nil)
		if binding.Failure != nil || binding.Expected == nil || binding.Expected.Hash != hash {
			t.Errorf("%s: binding = %#v, want the sha256 manifest", name, binding)
		}
	}
	if binding := checksumBindingForAsset(binary.Name, []*assets.Asset{binary, sha512}, nil); binding.Failure != nil || binding.Expected != nil {
		t.Errorf("sha512 manifest only: binding = %#v, want no checksum", binding)
	}
	if binding := checksumBindingForAsset(binary.Name, []*assets.Asset{binary, {Name: binary.Name + ".sha512", URL: "://never-fetched"}, sha256}, nil); failureReason(binding) != checksumUnsupportedAlgorithmFailure {
		t.Errorf("sha512 sidecar of the target: binding = %#v, want an unsupported algorithm", binding)
	}
}

func TestChecksumBindingAcceptsSHA256FileNamedAfterRelease(t *testing.T) {
	hash := strings.Repeat("a", 64)
	for target, checksumName := range map[string]string{
		"jwt-linux.tar.gz":         "jwt-linux.sha256",
		"spotify-tui-linux.tar.gz": "spotify-tui-linux.sha256",
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(hash + "  " + target + "\n"))
		}))
		defer server.Close()
		binding := checksumBindingForAsset(target, []*assets.Asset{{Name: target}, {Name: checksumName, URL: server.URL}}, nil)
		if binding.Failure != nil || binding.Expected == nil || binding.Expected.Hash != hash {
			t.Errorf("%s: binding = %#v", checksumName, binding)
		}
		sha512Name := strings.TrimSuffix(checksumName, ".sha256") + ".sha512"
		binding = checksumBindingForAsset(target, []*assets.Asset{{Name: target}, {Name: sha512Name, URL: server.URL}}, nil)
		if binding.Failure != nil || binding.Expected != nil {
			t.Errorf("%s: binding = %#v, want no checksum", sha512Name, binding)
		}
		parsed := parseManifestWithTargetCandidate(hash+"  "+target+"\n", checksumManifestRequest{Target: target, Manifest: sha512Name})
		if failureReason(parsed) != checksumUnsupportedAlgorithmFailure {
			t.Errorf("%s: parsed = %#v, want an unsupported algorithm", sha512Name, parsed)
		}
	}
}

func TestChecksumExpectationIsNotAFailure(t *testing.T) {
	hash := strings.Repeat("f", 64)
	expected := parseManifestWithTargetCandidate(hash, checksumManifestRequest{Target: "tool", Manifest: "tool.sha256"})
	if expected.Failure != nil || expected.Expected == nil {
		t.Fatalf("expectation was treated as verified: %#v", expected)
	}
}

func TestChecksumVerificationErrorMapsAssetMismatch(t *testing.T) {
	err := checksumVerificationError(fmt.Errorf("wrapped: %w", assets.ErrChecksumMismatch))
	var integrityErr *checksumIntegrityError
	if !errors.As(err, &integrityErr) || integrityErr.Reason != checksumMismatchFailure {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestChecksumBindingForAssetReportsRetrievalFailure(t *testing.T) {
	outcome := checksumBindingForAsset("tool", []*assets.Asset{{Name: "tool.sha256", URL: "://bad-url"}}, nil)
	if failureReason(outcome) != checksumRetrievalFailure {
		t.Fatalf("unexpected outcome: %#v", outcome)
	}
}

func TestChecksumBindingForAssetIgnoresUnrelatedSidecars(t *testing.T) {
	outcome := checksumBindingForAsset("tool.zip", []*assets.Asset{{Name: "other.zip.sha256", URL: "://bad-url"}}, nil)
	if outcome.Expected != nil || outcome.Failure != nil {
		t.Fatalf("unexpected outcome: %#v", outcome)
	}
}

// parseManifestWithTargetCandidate parses a manifest for a release whose only
// asset is the target, unless the request lists its assets.
func parseManifestWithTargetCandidate(content string, request checksumManifestRequest) checksumBindingResult {
	if request.Candidates == nil {
		request.Candidates = []string{request.Target}
	}
	return parseChecksumManifest(content, request)
}

func failureReason(binding checksumBindingResult) checksumFailureReason {
	var integrityErr *checksumIntegrityError
	if !errors.As(binding.Failure, &integrityErr) {
		return ""
	}
	return integrityErr.Reason
}

// parseSHA256Checksum binds fileName to its SHA-256 in content as manifest would.
func parseSHA256Checksum(content, fileName, manifest string, hashOrder []string) *expectedChecksum {
	return parseManifestWithTargetCandidate(content, checksumManifestRequest{Target: fileName, Candidates: []string{fileName}, Manifest: manifest, HashOrder: hashOrder}).Expected
}
