package providers

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/aaronflorey/bin/pkg/assets"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/caarlos0/log"
)

// Provider IDs are persisted in config.Binary.Provider.
const (
	idGitHub    = "github"
	idGitLab    = "gitlab"
	idCodeberg  = "codeberg"
	idForgejo   = "forgejo"
	idHashiCorp = "hashicorp"
	idGeneric   = "generic"
	idGoInstall = "goinstall"
	idDocker    = "docker"
)

const (
	dockerScheme    = "docker://"
	goInstallScheme = "goinstall://"
)

var ErrReleaseHistoryUnsupported = errors.New("release history unsupported")

var ErrInsecureHTTP = errors.New("insecure http downloads are disabled")

// File is a fetched artifact. Data owns temporary resources; callers must
// Close the File once they have consumed it.
type File struct {
	Data             io.Reader
	Name             string
	Version          string
	ReleaseTagPrefix string
	PackagePath      string
	// Kind says how the fetched file installs. The zero value is a binary.
	Kind assets.Kind
	// SourceAsset is the raw outer release asset name. PackagePath, when set,
	// remains the selected inner archive entry.
	SourceAsset string
	PublishedAt *time.Time
	// DownloadIntegrity verifies the raw release-asset bytes. InstalledIntegrity
	// verifies the bytes handed to the installer, when independently bound or
	// proven unchanged by processing.
	DownloadIntegrity  *config.IntegrityRecord
	InstalledIntegrity *config.IntegrityRecord
	// SelectionIntent is the portable selection resolved for this fetch. Source
	// provenance remains in SourceAsset and PackagePath.
	SelectionIntent *config.SelectionDescriptor
	// Evidence is the read-only record of the shared resolver's release,
	// archive-member, transformation, and download decisions for this fetch.
	Evidence *assets.ArtifactEvidence
	// BundledCompletion carries the exact completion script requested during
	// artifact processing. BundledCompletionName is its archive member identity.
	BundledCompletion     []byte
	BundledCompletionName string
}

// Close releases the resources behind Data. It is safe on a nil File.
func (f *File) Close() error {
	if f == nil {
		return nil
	}
	closer, ok := f.Data.(io.Closer)
	if !ok {
		return nil
	}
	if err := closer.Close(); err != nil {
		log.Debugf("Error closing fetched binary stream: %v", err)
		return err
	}
	return nil
}

type ReleaseInfo struct {
	Version     string
	URL         string
	Assets      []string
	PublishedAt *time.Time
	// Prerelease is the provider's own flag; it stays false where the provider
	// has none.
	Prerelease bool
}

type FetchOpts struct {
	All                      bool
	AutoSelect               string
	PackageName              string
	PackagePath              string
	Kinds                    []assets.Kind
	PreferSystemPackage      bool
	PackageType              string
	SkipPathCheck            bool
	Version                  string
	ReleaseTagPrefix         string
	NonInteractive           bool
	SelectionIntent          *config.SelectionDescriptor
	BundledCompletionShell   string
	BundledCompletionCommand string
}

// FilterOpts maps the request onto the asset filter configuration.
func (o *FetchOpts) FilterOpts() *assets.FilterOpts {
	return &assets.FilterOpts{
		SkipScoring:              o.All,
		AutoSelect:               o.AutoSelect,
		PackagePath:              o.PackagePath,
		SkipPathCheck:            o.SkipPathCheck,
		PackageName:              o.PackageName,
		Kinds:                    o.Kinds,
		PreferSystemPackage:      o.PreferSystemPackage,
		PackageType:              o.PackageType,
		NonInteractive:           o.NonInteractive,
		SelectionIntent:          o.SelectionIntent,
		BundledCompletionShell:   o.BundledCompletionShell,
		BundledCompletionCommand: o.BundledCompletionCommand,
	}
}

type CleanupOpts struct {
	Version string
}

type Provider interface {
	// Fetch downloads, verifies and processes the requested release, returning
	// an open stream the caller must Close.
	Fetch(*FetchOpts) (*File, error)
	// GetLatestVersion returns the latest release of this binary.
	GetLatestVersion() (*ReleaseInfo, error)
	GetID() string
}

// releaseHistoryProvider is implemented by providers that can list releases.
type releaseHistoryProvider interface {
	ListReleases(limit int) ([]*ReleaseInfo, error)
}

// CleanupProvider is implemented by providers whose installs leave state
// outside the installed file, such as pulled images.
type CleanupProvider interface {
	Cleanup(*CleanupOpts) error
}

func GetReleaseHistory(p Provider, limit int) ([]*ReleaseInfo, error) {
	historyProvider, ok := p.(releaseHistoryProvider)
	if !ok {
		return nil, fmt.Errorf("%w for provider %q", ErrReleaseHistoryUnsupported, p.GetID())
	}

	return historyProvider.ListReleases(limit)
}

type providerSource struct {
	id     string
	scheme string
	host   string
	proto  Provider
	build  func(source string, parsed *url.URL) (Provider, error)
}

// sources is the one table of provider identities. A source selects a provider
// by URL scheme (docker, goinstall) or by host or subdomain (forges); generic
// has neither and takes any other http(s) URL. proto is a typed nil that lets
// the table report which optional interfaces a provider implements.
var sources = []providerSource{
	{id: idDocker, scheme: dockerScheme, proto: (*docker)(nil), build: func(source string, _ *url.URL) (Provider, error) {
		return newDocker(trimPrefixFold(source, dockerScheme))
	}},
	{id: idGoInstall, scheme: goInstallScheme, proto: (*goinstall)(nil), build: func(source string, _ *url.URL) (Provider, error) {
		return newGoInstall(trimPrefixFold(source, goInstallScheme))
	}},
	{id: idGitHub, host: "github.com", proto: (*gitHub)(nil), build: func(_ string, u *url.URL) (Provider, error) { return newGitHub(u) }},
	{id: idGitLab, host: "gitlab.com", proto: (*gitLab)(nil), build: func(_ string, u *url.URL) (Provider, error) { return newGitLab(u) }},
	{id: idCodeberg, host: "codeberg.org", proto: (*codeberg)(nil), build: func(_ string, u *url.URL) (Provider, error) { return newCodeberg(u, newProviderHTTPClient()) }},
	{id: idForgejo, host: "code.forgejo.org", proto: (*codeberg)(nil), build: func(_ string, u *url.URL) (Provider, error) { return newForgejo(u, newProviderHTTPClient()) }},
	{id: idHashiCorp, host: "releases.hashicorp.com", proto: (*hashiCorp)(nil), build: func(_ string, u *url.URL) (Provider, error) { return newHashiCorp(u) }},
	{id: idGeneric, proto: (*genericURL)(nil), build: func(_ string, u *url.URL) (Provider, error) { return newGenericURL(u), nil }},
}

func sourceByID(id string) *providerSource {
	for i := range sources {
		if sources[i].id == id {
			return &sources[i]
		}
	}
	return nil
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

func trimPrefixFold(s, prefix string) string {
	if hasPrefixFold(s, prefix) {
		return s[len(prefix):]
	}
	return s
}

// parseSourceURL parses a source that may omit its scheme, defaulting to https.
func parseSourceURL(raw string) (*url.URL, error) {
	if i := strings.Index(raw, "://"); i < 0 || strings.ContainsAny(raw[:i], "/?#") {
		raw = "https://" + raw
	}
	return url.Parse(raw)
}

// detect resolves which provider handles source. A forced provider wins over
// anything the source says and must be known. The parsed URL is nil for
// docker and goinstall sources.
func detect(source, forced string) (id string, parsed *url.URL, err error) {
	if forced != "" {
		entry := sourceByID(forced)
		if entry == nil {
			return "", nil, fmt.Errorf("unknown provider %q", forced)
		}
		if entry.scheme != "" {
			return entry.id, nil, nil
		}
		if parsed, err = parseSourceURL(source); err != nil {
			return "", nil, err
		}
		return entry.id, parsed, nil
	}

	for _, entry := range sources {
		if entry.scheme != "" && hasPrefixFold(source, entry.scheme) {
			return entry.id, nil, nil
		}
	}
	if parsed, err = parseSourceURL(source); err != nil {
		return "", nil, err
	}
	for _, entry := range sources {
		if entry.host != "" && hostIsOrSubdomain(parsed.Hostname(), entry.host) {
			return entry.id, parsed, nil
		}
	}
	if parsed.Scheme == "http" || parsed.Scheme == "https" {
		return idGeneric, parsed, nil
	}
	return "", nil, fmt.Errorf("can't find provider for url %s", source)
}

func New(u, forced string) (Provider, error) {
	id, parsed, err := detect(u, forced)
	if err != nil {
		return nil, err
	}
	return sourceByID(id).build(u, parsed)
}

// KnownID reports whether id names a provider.
func KnownID(id string) bool {
	return sourceByID(id) != nil
}

// SideEffect explains why fetching source is not read-only, or returns "" when
// it only reads remote metadata and files.
func SideEffect(source, forced string) string {
	id, _, _ := detect(strings.TrimSpace(source), strings.TrimSpace(forced))
	switch id {
	case idDocker:
		return "image pulls are effectful"
	case idGoInstall:
		return "builds execute processes"
	}
	return ""
}

// NeedsCleanup reports whether removing a binary installed from source
// requires its provider's Cleanup.
func NeedsCleanup(source, forced string) bool {
	id, _, _ := detect(source, forced)
	entry := sourceByID(id)
	if entry == nil {
		return false
	}
	_, ok := entry.proto.(CleanupProvider)
	return ok
}

// LooksLikeURL reports whether input is a URL or a scheme-less URL on a known
// forge, as opposed to a binary name or path.
func LooksLikeURL(input string) bool {
	if strings.Contains(input, "://") {
		return true
	}
	for _, entry := range sources {
		if entry.host != "" && hasPrefixFold(input, entry.host+"/") {
			return true
		}
	}
	return false
}

// ValidateURL rejects an http:// source that would be downloaded as a generic
// URL unless allowInsecureHTTP opts in. Sources handled by a forge provider are
// not generic downloads.
func ValidateURL(u, provider string, allowInsecureHTTP bool) error {
	if allowInsecureHTTP || !hasPrefixFold(strings.TrimSpace(u), "http://") {
		return nil
	}
	id, _, err := detect(u, provider)
	if err != nil {
		return err
	}
	if id != idGeneric {
		return nil
	}
	return fmt.Errorf("%w for %s; rerun with --allow-insecure-http to opt in", ErrInsecureHTTP, u)
}
