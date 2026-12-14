package assets

import (
	"path"
	"slices"
	"strings"

	"github.com/aaronflorey/bin/pkg/systempackage"
)

// packageManagerAvailable is replaced by tests that need fixed package
// managers.
var packageManagerAvailable = systempackage.ManagerAvailable

// filterInstallableAssets keeps the assets this install may use: every kind
// opts allows, with system packages limited to the types whose package manager
// is present. Operating-system and architecture compatibility is decided later
// by release resolution.
func filterInstallableAssets(opts *FilterOpts, as []*Asset) []*Asset {
	installable := make([]*Asset, 0, len(as))
	for _, asset := range as {
		if isNonExecutableName(asset.Name) {
			continue
		}
		kind, packageType, ok := classifyAssetForFilter(opts, asset.Name)
		if !ok || !opts.allowsKind(kind) {
			continue
		}
		if kind != KindBinary && !opts.allowsPackage(packageType) {
			continue
		}
		installable = append(installable, asset)
	}
	return installable
}

// classifyAssetForFilter applies an explicit app request to supported archive
// names whose contents, rather than suffix, will establish their kind.
func classifyAssetForFilter(opts *FilterOpts, name string) (Kind, string, bool) {
	appRequested := systempackage.NormalizeType(opts.PackageType) == systempackage.TypeApp || slices.Contains(opts.Kinds, KindAppBundle)
	if appRequested && isMemberArchiveAsset(name) && !looksLikePackageArtifact(name) {
		return KindAppBundle, systempackage.TypeApp, true
	}
	return classifyAsset(name)
}

func (o *FilterOpts) allowsKind(kind Kind) bool {
	if systempackage.NormalizeType(o.PackageType) == systempackage.TypeApp && kind != KindAppBundle {
		return false
	}
	return len(o.Kinds) == 0 || slices.Contains(o.Kinds, kind)
}

// allowsPackage reports whether a system package type may be installed: it
// must match --package-type and its package manager must be available.
func (o *FilterOpts) allowsPackage(packageType string) bool {
	if o.PackageType != "" && systempackage.NormalizeType(o.PackageType) != packageType {
		return false
	}
	return packageManagerAvailable(packageType)
}

// byproductKind says what a release byproduct accompanies an artifact as.
type byproductKind uint8

const (
	// signatureByproduct covers signatures, attestations, SBOMs and other
	// release documents.
	signatureByproduct byproductKind = iota + 1
	// checksumByproduct is a checksum sidecar or manifest, of any hash
	// algorithm.
	checksumByproduct
	// metadataByproduct is a file that is not an artifact but whose content
	// cannot be told from its name, such as a ".sha" sidecar.
	metadataByproduct
)

// byproduct matches the name of a file that accompanies a release artifact
// without being one. A suffix entry matches the end of a name, any other the
// text anywhere in it.
type byproduct struct {
	kind   byproductKind
	text   string
	suffix bool
}

// releaseByproducts is the one list of release files that are not artifacts.
// Entries that another entry already matches are omitted: the ".json" suffix
// covers every ".<kind>.json" attestation file, and the "sha256sum" fragment
// covers the ".sha256sum" suffix. A bare "sha256" is not a fragment: it also
// appears in executable names such as "sha256tree" and "tool-sha256-linux".
var releaseByproducts = []byproduct{
	{signatureByproduct, ".sig", true}, {signatureByproduct, ".minisig", true},
	{signatureByproduct, ".pem", true}, {signatureByproduct, ".crt", true}, {signatureByproduct, ".cer", true},
	{signatureByproduct, ".asc", true}, {signatureByproduct, ".proof", true}, {signatureByproduct, ".gpgsig", true},
	{signatureByproduct, ".b3", true}, {signatureByproduct, ".blockmap", true}, {signatureByproduct, ".bundle", true},
	// A release JSON document is metadata, even when it does not carry one of
	// the more specific provenance names below.
	{signatureByproduct, ".json", true},
	{signatureByproduct, "intoto", false}, {signatureByproduct, "sigstore", false},
	{signatureByproduct, "sbom", false}, {signatureByproduct, "spdx", false}, {signatureByproduct, "cyclonedx", false},
	{signatureByproduct, "provenance", false}, {signatureByproduct, "attest", false},

	{checksumByproduct, ".sha256", true}, {checksumByproduct, ".sha256.txt", true}, {checksumByproduct, ".sum", true},
	{checksumByproduct, ".sha512", true}, {checksumByproduct, ".sha1", true}, {checksumByproduct, ".md5", true},
	{checksumByproduct, ".sha512sum", true}, {checksumByproduct, ".sha1sum", true}, {checksumByproduct, ".md5sum", true},
	{checksumByproduct, "checksum", false}, {checksumByproduct, "sha256sum", false}, {checksumByproduct, "sha512sum", false},

	{metadataByproduct, ".sha", true},
}

func (b byproduct) matches(lower string) bool {
	if b.suffix {
		return strings.HasSuffix(lower, b.text)
	}
	return strings.Contains(lower, b.text)
}

func matchesByproduct(name string, kinds ...byproductKind) bool {
	lower := strings.ToLower(name)
	return slices.ContainsFunc(releaseByproducts, func(b byproduct) bool {
		return slices.Contains(kinds, b.kind) && b.matches(lower)
	})
}

// IsSignatureFile reports whether name is a signature, attestation or other
// release document that sits beside an artifact.
func IsSignatureFile(name string) bool { return matchesByproduct(name, signatureByproduct) }

// IsChecksumFile reports whether name is a checksum sidecar or manifest of any
// hash algorithm ("tool.sha256", "checksums.txt", "tool.md5sum").
func IsChecksumFile(name string) bool { return matchesByproduct(name, checksumByproduct) }

var (
	// nonBinaryPackageSuffixes are package formats outside systempackage that
	// bin never installs as a binary.
	nonBinaryPackageSuffixes = []string{".whl", ".pkg"}

	archiveJunkSuffixes = []string{
		".md", ".markdown", ".rst", ".adoc", ".txt", ".rtf",
		".html", ".htm", ".pdf",
		".png", ".jpg", ".jpeg", ".gif", ".svg",
		".yml", ".yaml", ".json", ".toml", ".ini", ".tpl",
		".example", ".sample",
	}

	archiveJunkBaseNames = []string{
		"license", "unlicense", "copying", "notice",
		"readme", "changelog", "changes", "news",
		"authors", "contributors", "contributing",
		"installation",
	}

	archiveJunkDirs = []string{"/contrib/", "/man/", "/manpages/"}

	compressedArchiveSuffixes = []string{".gz", ".xz", ".bz2", ".zst"}

	deltaSuffixes = []string{".bsdiff", ".bspatch", ".patch", ".diff", ".delta", ".zsync"}
)

func hasAnySuffix(s string, suffixes []string) bool {
	return slices.ContainsFunc(suffixes, func(suffix string) bool { return strings.HasSuffix(s, suffix) })
}

func containsAny(s string, substrings []string) bool {
	return slices.ContainsFunc(substrings, func(substring string) bool { return strings.Contains(s, substring) })
}

// IsKnownNonRunnableName reports whether name identifies a release byproduct
// which must never be treated as a runnable payload. It intentionally covers
// compressed delta files as well as metadata, because neither can become safe
// merely by being explicitly selected.
func IsKnownNonRunnableName(name string) bool {
	lower := strings.ToLower(normalizedAssetBasename(name))
	if looksLikeMetadataAsset(lower) {
		return true
	}
	for _, compression := range compressedArchiveSuffixes {
		if strings.HasSuffix(lower, compression) && looksLikeMetadataAsset(strings.TrimSuffix(lower, compression)) {
			return true
		}
	}
	for _, suffix := range deltaSuffixes {
		if strings.HasSuffix(lower, suffix) || slices.ContainsFunc(compressedArchiveSuffixes, func(compression string) bool { return strings.HasSuffix(lower, suffix+compression) }) {
			return true
		}
	}
	return false
}

func looksLikeMetadataAsset(name string) bool {
	lower := strings.ToLower(name)
	return slices.ContainsFunc(releaseByproducts, func(b byproduct) bool { return b.matches(lower) })
}

// looksLikePackageArtifact reports whether name is a package file bin does not
// install as a binary.
func looksLikePackageArtifact(name string) bool {
	return systempackage.FileOS(name) != "" || hasAnySuffix(strings.ToLower(name), nonBinaryPackageSuffixes)
}

// isNonExecutableName reports names that never carry a runnable payload:
// release byproducts, delta files and shared libraries.
func isNonExecutableName(name string) bool {
	return IsKnownNonRunnableName(name) || looksLikeLibrary(name)
}

func looksLikeArchiveJunk(name string) bool {
	normalized := strings.ToLower(strings.ReplaceAll(name, "\\", "/"))
	normalizedWithRoot := "/" + strings.TrimPrefix(normalized, "/")
	base := path.Base(normalized)
	if strings.Contains(normalizedWithRoot, ".dist-info/") || strings.Contains(normalizedWithRoot, ".egg-info/") {
		return true
	}

	if containsAny(normalizedWithRoot, archiveJunkDirs) || isCompletionArtifact(name) || hasAnySuffix(base, archiveJunkSuffixes) {
		return true
	}

	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if slices.Contains(compressedArchiveSuffixes, ext) {
		innerExt := path.Ext(stem)
		if looksLikeManPageExt(innerExt) {
			return true
		}
		ext = innerExt
		stem = strings.TrimSuffix(stem, innerExt)
	}

	if looksLikeManPageExt(ext) {
		return true
	}

	for _, junk := range archiveJunkBaseNames {
		if stem == junk || strings.HasPrefix(stem, junk+"-") || strings.HasPrefix(stem, junk+"_") {
			return true
		}
	}

	return false
}

func looksLikeManPageExt(ext string) bool {
	if len(ext) != 2 {
		return false
	}

	ch := ext[1]
	return ext[0] == '.' && ch >= '1' && ch <= '9'
}
