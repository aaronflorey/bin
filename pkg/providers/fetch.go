package providers

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/aaronflorey/bin/pkg/assets"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/caarlos0/log"
)

// defaultReleaseHistoryLimit is the page size for release listings.
const defaultReleaseHistoryLimit = 100

// ErrNoReleaseInLane reports that a release lane has no release among the
// newest ones listed.
var ErrNoReleaseInLane = errors.New("no release in lane")

func errNoReleases(owner, repo string) error {
	return fmt.Errorf("repository %s/%s does not have releases", owner, repo)
}

// releaseLane picks one release of a repository: an explicit tag, else the
// newest release of a tag-prefix lane, else the latest release.
type releaseLane[R any] struct {
	repo   string
	tagOf  func(R) string
	byTag  func(tag string) (R, error)
	latest func() (R, error)
	// list is nil for providers without release history; prefix lanes are then
	// ignored.
	list func(limit int) ([]R, error)
	// cachedLane optionally answers a prefix lookup without listing releases.
	cachedLane func(prefix string) (R, bool)
}

func (l releaseLane[R]) release(tag, prefix string) (R, error) {
	var zero R
	switch {
	case tag != "":
		log.Infof("Getting %s release for %s", tag, l.repo)
		return l.byTag(tag)
	case prefix != "" && l.list != nil:
		log.Infof("Getting latest %q release for %s", prefix, l.repo)
		if l.cachedLane != nil {
			if release, ok := l.cachedLane(prefix); ok {
				return release, nil
			}
		}
		releases, err := l.list(defaultReleaseHistoryLimit)
		if err != nil {
			return zero, err
		}
		return newestInLane(releases, l.tagOf, prefix, "repository "+l.repo)
	default:
		log.Infof("Getting latest release for %s", l.repo)
		return l.latest()
	}
}

// newestInLane returns the first release of a newest-first listing that
// belongs to the release lane prefix. subject names what was listed in the
// error for a lane with no release.
func newestInLane[R any](releases []R, tagOf func(R) string, prefix, subject string) (R, error) {
	prefix = strings.TrimSpace(prefix)
	if i := slices.IndexFunc(releases, func(r R) bool { return matchesReleaseTagPrefix(tagOf(r), prefix) }); i >= 0 {
		return releases[i], nil
	}
	var zero R
	return zero, fmt.Errorf("%s does not have a release with prefix %q: %w", subject, prefix, ErrNoReleaseInLane)
}

// LatestInLane returns the release a binary tracking release lane prefix
// should be on, by the same rules Fetch applies: an empty prefix, or a
// provider without release history, means the latest release; otherwise it is
// the newest release of the lane, and a lane with no release is an error.
func LatestInLane(p Provider, prefix string) (*ReleaseInfo, error) {
	history, ok := p.(releaseHistoryProvider)
	if prefix == "" || !ok {
		return p.GetLatestVersion()
	}
	releases, err := history.ListReleases(defaultReleaseHistoryLimit)
	if err != nil {
		return nil, err
	}
	return newestInLane(releases, func(r *ReleaseInfo) string { return r.Version }, prefix, "provider "+p.GetID())
}

// maxAssetAttempts caps how many assets of one release are downloaded in search
// of a runnable payload.
const maxAssetAttempts = 3

// releaseFetch describes one release's downloadable files for fetchReleaseAsset.
type releaseFetch struct {
	// provider and repo label log lines; name is what the asset filter treats as
	// the product name.
	provider    string
	repo        string
	name        string
	version     string
	publishedAt *time.Time
	candidates  []*assets.Asset
	// headers are sent when downloading the selected asset and its checksum files.
	headers map[string]string
	// advertisedDigest, when set, reports a checksum the provider publishes for
	// the selected asset. It takes precedence over checksum manifests.
	advertisedDigest func(assetName string) checksumBindingResult
}

// fetchReleaseAsset selects the asset matching opts from the release, binds it
// to a published checksum, and downloads and processes it. When an asset bin
// chose holds nothing runnable on this host, it selects again without it.
func fetchReleaseAsset(opts *FetchOpts, rel releaseFetch) (*File, error) {
	filterOpts := opts.FilterOpts()
	candidates := rel.candidates
	var firstErr error
	for attempt := 1; ; attempt++ {
		f := assets.NewFilter(filterOpts)
		log.Debugf("Filtering %d %s assets for %s (autoSelect=%q)", len(candidates), rel.provider, rel.repo, opts.AutoSelect)
		gf, err := f.FilterAssets(rel.name, candidates)
		if err != nil {
			log.WithError(err).Debugf("%s asset filtering failed for %s", rel.provider, rel.repo)
			return nil, cmp.Or(firstErr, err)
		}

		file, err := fetchSelectedAsset(opts, rel, f, gf)
		if err == nil {
			return file, nil
		}
		if !assets.IsNoRunnablePayload(err) {
			return nil, err
		}
		firstErr = cmp.Or(firstErr, err)
		if attempt == maxAssetAttempts || opts.AutoSelect != "" || f.PromptedUser() {
			return nil, firstErr
		}

		log.Infof("%s asset %q holds nothing runnable on this host, trying another", rel.provider, gf.Name)
		candidates = slices.DeleteFunc(slices.Clone(candidates), func(a *assets.Asset) bool { return a.Name == gf.Name })
		// The replacement must install the same way as the asset it replaces.
		next := *filterOpts
		next.Kinds = []assets.Kind{assets.KindOf(gf.Name)}
		filterOpts = &next
	}
}

// fetchSelectedAsset verifies, downloads and processes the asset f selected.
func fetchSelectedAsset(opts *FetchOpts, rel releaseFetch, f *assets.Filter, gf *assets.FilteredAsset) (*File, error) {
	log.Debugf("Selected %s asset %q from %s", rel.provider, gf.Name, rel.repo)
	gf.ExtraHeaders = maps.Clone(rel.headers)

	var binding checksumBindingResult
	if rel.advertisedDigest != nil {
		binding = rel.advertisedDigest(gf.Name)
	}
	if binding.Expected == nil && binding.Failure == nil {
		binding = checksumBindingForAsset(gf.Name, rel.candidates, gf.ExtraHeaders)
	}
	if binding.Failure != nil {
		log.WithError(binding.Failure).Debugf("%s checksum lookup failed for %s asset %q", rel.provider, rel.repo, gf.Name)
		return nil, binding.Failure
	}

	expectedSHA := ""
	if binding.Expected != nil {
		expectedSHA = binding.Expected.Hash
	}
	outFile, err := f.ProcessURL(gf, expectedSHA)
	if err != nil {
		err = checksumVerificationError(err)
		log.WithError(err).Debugf("%s asset processing failed for %s asset %q", rel.provider, rel.repo, gf.Name)
		return nil, err
	}

	download, installed := integrityRecords(binding.Expected, outFile.DownloadSHA256, outFile.InstalledSHA256, outFile.UnchangedBytes)
	return &File{
		Data:                  outFile.Source,
		Name:                  outFile.Name,
		Kind:                  outFile.Kind,
		Version:               rel.version,
		ReleaseTagPrefix:      fetchedReleaseTagPrefix(rel.version, opts.ReleaseTagPrefix),
		PackagePath:           outFile.PackagePath,
		SourceAsset:           gf.Name,
		PublishedAt:           rel.publishedAt,
		DownloadIntegrity:     download,
		InstalledIntegrity:    installed,
		SelectionIntent:       f.SelectionIntent(),
		Evidence:              f.Evidence(),
		BundledCompletion:     outFile.BundledCompletion,
		BundledCompletionName: outFile.BundledCompletionName,
	}, nil
}

// integrityRecords reports what a checksum binding proved. Archive checksums
// are verified against the download; the installed bytes carry the same proof
// only when processing left them unchanged.
func integrityRecords(expected *expectedChecksum, downloadSHA, installedSHA string, unchanged bool) (download, installed *config.IntegrityRecord) {
	if expected == nil {
		return nil, nil
	}
	record := func(scope, observed string) *config.IntegrityRecord {
		return &config.IntegrityRecord{Algorithm: "sha256", Expected: expected.Hash, Observed: observed, Source: expected.Source, Scope: scope, Result: "verified"}
	}
	download = record("download", downloadSHA)
	if unchanged {
		installed = record("installed", installedSHA)
	}
	return download, installed
}

// tokenAuthHeaders are the headers for downloading release assets from
// GitHub-compatible forges.
func tokenAuthHeaders(token string) map[string]string {
	headers := map[string]string{"Accept": "application/octet-stream"}
	if token != "" {
		headers["Authorization"] = "token " + token
	}
	return headers
}

// releaseAssetNames returns the trimmed, non-empty names of a release's files.
func releaseAssetNames[T any](items []T, name func(T) string) []string {
	names := make([]string, 0, len(items))
	for _, item := range items {
		if n := strings.TrimSpace(name(item)); n != "" {
			names = append(names, n)
		}
	}
	return names
}

func releaseInfos[R any](releases []R, info func(R) *ReleaseInfo) []*ReleaseInfo {
	history := make([]*ReleaseInfo, 0, len(releases))
	for _, release := range releases {
		history = append(history, info(release))
	}
	return history
}
