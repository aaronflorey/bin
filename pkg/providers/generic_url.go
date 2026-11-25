package providers

import (
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/aaronflorey/bin/pkg/assets"
	"github.com/aaronflorey/bin/pkg/binfs"
	"github.com/hashicorp/go-version"
)

const genericFallbackFilename = "downloaded-binary"

var semverFilenameRegexp = regexp.MustCompile(`(?i)v?\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?`)

type genericURL struct {
	url *url.URL
	// client serves metadata probes; downloadClient serves the artifact body,
	// which can take longer than a metadata request is allowed to.
	client         *http.Client
	downloadClient *http.Client
}

type metadataResult struct {
	statusCode         int
	finalURL           string
	contentDisposition string
}

func newGenericURL(u *url.URL) *genericURL {
	return &genericURL{
		url:            u,
		client:         newProviderHTTPClient(),
		downloadClient: assets.DownloadClient,
	}
}

func (g *genericURL) Fetch(opts *FetchOpts) (*File, error) {
	req, err := http.NewRequest(http.MethodGet, g.url.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := g.downloadClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode > 299 {
		return nil, fmt.Errorf("downloading %s failed with status %d", g.url.String(), resp.StatusCode)
	}

	finalURL := ""
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	filename := resolvedFilename(resp.Header.Get("Content-Disposition"), finalURL, g.url.String())
	if err := binfs.ValidatePortableName(filename); err != nil {
		return nil, fmt.Errorf("invalid provider filename %q: %w", filename, err)
	}
	version := opts.Version
	if version == "" {
		version = extractVersionFromFilename(filename)
	}
	if version == "" {
		return nil, fmt.Errorf("unable to infer version from filename %q", filename)
	}
	name := assets.SanitizeName(filename, version)
	if err := binfs.ValidatePortableName(name); err != nil {
		return nil, fmt.Errorf("invalid provider filename %q: %w", name, err)
	}

	f := assets.NewFilter(opts.FilterOpts())
	if _, err := f.FilterAssets(name, []*assets.Asset{{Name: filename}}); err != nil {
		return nil, err
	}

	outFile, err := f.ProcessReader(name, resp.ContentLength, resp.Body, "")
	if err != nil {
		return nil, err
	}

	return &File{
		Data:                  outFile.Source,
		Name:                  outFile.Name,
		Kind:                  assets.KindOf(filename),
		SourceAsset:           filename,
		Version:               version,
		PackagePath:           outFile.PackagePath,
		SelectionIntent:       f.SelectionIntent(),
		Evidence:              f.Evidence(),
		BundledCompletion:     outFile.BundledCompletion,
		BundledCompletionName: outFile.BundledCompletionName,
	}, nil
}

func (g *genericURL) GetLatestVersion() (*ReleaseInfo, error) {
	metadata, err := g.probeMetadata()
	if err != nil {
		return nil, err
	}

	filename := resolvedFilename(metadata.contentDisposition, metadata.finalURL, g.url.String())
	ver := extractVersionFromFilename(filename)
	if ver == "" {
		return nil, fmt.Errorf("unable to infer version from filename %q", filename)
	}

	releaseURL := metadata.finalURL
	if releaseURL == "" {
		releaseURL = g.url.String()
	}

	return &ReleaseInfo{
		Version: ver,
		URL:     releaseURL,
	}, nil
}

func (g *genericURL) GetID() string {
	return idGeneric
}

func (g *genericURL) probeMetadata() (*metadataResult, error) {
	headResult, err := g.metadataRequest(http.MethodHead, false)
	if err != nil {
		return nil, err
	}

	if headResult.statusCode == http.StatusMethodNotAllowed ||
		headResult.statusCode == http.StatusNotImplemented ||
		(headResult.contentDisposition == "" && filenameFromURL(headResult.finalURL) == "") {
		return g.metadataRequest(http.MethodGet, true)
	}

	return headResult, nil
}

func (g *genericURL) metadataRequest(method string, lightweight bool) (*metadataResult, error) {
	req, err := http.NewRequest(method, g.url.String(), nil)
	if err != nil {
		return nil, err
	}
	if lightweight {
		req.Header.Set("Range", "bytes=0-0")
	}

	resp, err := g.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= http.StatusBadRequest &&
		resp.StatusCode != http.StatusMethodNotAllowed &&
		resp.StatusCode != http.StatusNotImplemented {
		return nil, fmt.Errorf("probing %s failed with status %d", g.url.String(), resp.StatusCode)
	}

	result := &metadataResult{
		statusCode:         resp.StatusCode,
		contentDisposition: resp.Header.Get("Content-Disposition"),
	}
	if resp.Request != nil && resp.Request.URL != nil {
		result.finalURL = resp.Request.URL.String()
	}

	return result, nil
}

func extractVersionFromFilename(name string) string {
	matches := semverFilenameRegexp.FindAllString(name, -1)
	if len(matches) == 0 {
		return ""
	}

	var highest *version.Version
	for _, raw := range matches {
		sv, err := version.NewVersion(raw)
		if err != nil {
			continue
		}

		if highest == nil || sv.GreaterThan(highest) {
			highest = sv
		}
	}

	if highest == nil {
		return ""
	}

	return highest.String()
}

func filenameFromContentDisposition(headerValue string) string {
	if headerValue == "" {
		return ""
	}

	_, params, err := mime.ParseMediaType(headerValue)
	if err != nil {
		return ""
	}

	return strings.TrimSpace(params["filename"])
}

func filenameFromURL(raw string) string {
	if raw == "" {
		return ""
	}

	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}

	base := path.Base(strings.TrimSpace(u.Path))
	switch base {
	case "", ".", "/":
		return ""
	default:
		return base
	}
}

func resolvedFilename(contentDisposition, finalURL, originalURL string) string {
	if n := filenameFromContentDisposition(contentDisposition); n != "" {
		return n
	}
	if n := filenameFromURL(finalURL); n != "" {
		return n
	}
	if n := filenameFromURL(originalURL); n != "" {
		return n
	}
	return genericFallbackFilename
}
