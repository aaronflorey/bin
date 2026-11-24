package cmd

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"sync"

	"github.com/aaronflorey/bin/pkg/assets"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/providers"
	"github.com/spf13/cobra"
	"mvdan.cc/xurls/v2"
)

const inspectSchemaVersion = 1

const (
	inspectStatusResolved   = "resolved"
	inspectStatusUnresolved = "unresolved"
	inspectStatusFailed     = "failed"
)

type inspectCmd struct {
	cmd  *cobra.Command
	opts inspectOpts
}

type inspectOpts struct {
	json     bool
	provider string
}

func newInspectCmd() *inspectCmd {
	root := &inspectCmd{}
	cmd := &cobra.Command{
		Use:   "inspect <source>",
		Short: "Report artifact resolution without installing",
		Long: "Resolve a supported release or generic-URL artifact read-only and report the " +
			"selection, transformations, and integrity decisions that installation would make.\n\n" +
			"--json is required and is the only supported output. Inspection never creates or mutates " +
			"configuration, cache, log, or install state and never runs hooks, downloaded programs, " +
			"package managers, or completion work. Effectful Docker and Go-install sources and forced " +
			"non-release providers are rejected before any fetch.",
		Args:          cobra.ExactArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE:          root.run,
	}

	root.cmd = cmd
	markReadOnly(cmd)
	cmd.Flags().BoolVar(&root.opts.json, "json", false, "Emit the stable JSON report on stdout (required)")
	cmd.Flags().StringVarP(&root.opts.provider, "provider", "p", "", "Forces a specific read-only provider")
	return root
}

func (root *inspectCmd) run(cmd *cobra.Command, args []string) (err error) {
	if !root.opts.json {
		return fmt.Errorf("inspect requires --json to emit its report; diagnostics are not a supported output mode")
	}

	source := strings.TrimSpace(args[0])
	if err := validateInspectSource(source, root.opts.provider); err != nil {
		return err
	}

	resolved := resolveFetchRequest(source, root.opts.provider, providers.FetchOpts{NonInteractive: true})

	provider, err := newProvider(resolved.url, root.opts.provider)
	if err != nil {
		return redactInspectError(err)
	}

	fetchOpts := resolved.fetchOpts

	file, fetchErr := provider.Fetch(&fetchOpts)
	if file != nil {
		// The fetched stream owns any bounded temporary download and processing
		// resources; close it on success and on report encoding or write failure.
		// Surface close failures on the diagnostic channel instead of stdout.
		defer func() {
			if closeErr := file.Close(); closeErr != nil {
				err = errors.Join(err, closeErr)
			}
		}()
	}

	report := buildInspectReport(resolved.url, provider.GetID(), file, fetchErr)
	if err := writeJSON(cmd.OutOrStdout(), report); err != nil {
		return fmt.Errorf("write inspect report: %w", err)
	}
	return nil
}

// validateInspectSource rejects effectful sources and forced providers before
// any provider construction, version discovery, fetch, or process execution.
func validateInspectSource(source, provider string) error {
	if effect := providers.SideEffect(source, provider); effect != "" {
		return fmt.Errorf("inspect does not support this source: %s", effect)
	}
	if provider != "" && !providers.KnownID(provider) {
		return fmt.Errorf("unsupported inspect provider %q", provider)
	}
	return nil
}

type inspectReport struct {
	SchemaVersion   int                     `json:"schema_version"`
	Source          inspectSourceReport     `json:"source"`
	Status          string                  `json:"status"`
	Reason          string                  `json:"reason,omitempty"`
	Artifact        *inspectArtifactReport  `json:"artifact,omitempty"`
	Release         *inspectReleaseReport   `json:"release,omitempty"`
	Archive         *inspectArchiveReport   `json:"archive,omitempty"`
	Transformations []string                `json:"transformations,omitempty"`
	Integrity       *inspectIntegrityReport `json:"integrity,omitempty"`
	Error           string                  `json:"error,omitempty"`
}

type inspectSourceReport struct {
	URL      string `json:"url"`
	Provider string `json:"provider,omitempty"`
	Version  string `json:"version,omitempty"`
}

type inspectArtifactReport struct {
	Name        string `json:"name,omitempty"`
	SourceAsset string `json:"source_asset,omitempty"`
	PackagePath string `json:"package_path,omitempty"`
}

type inspectReleaseReport struct {
	Selected        string                   `json:"selected,omitempty"`
	Reason          string                   `json:"reason,omitempty"`
	PersistedReason string                   `json:"persisted_reason,omitempty"`
	Ambiguous       []string                 `json:"ambiguous,omitempty"`
	Candidates      []inspectCandidateReport `json:"candidates,omitempty"`
}

type inspectCandidateReport struct {
	ID         string   `json:"id"`
	Product    string   `json:"product,omitempty"`
	Format     string   `json:"format,omitempty"`
	OS         []string `json:"os,omitempty"`
	Arch       []string `json:"arch,omitempty"`
	ABI        []string `json:"abi,omitempty"`
	CPUVariant []string `json:"cpu_variant,omitempty"`
	Eligible   bool     `json:"eligible"`
	Selected   bool     `json:"selected"`
}

type inspectArchiveReport struct {
	Selected   string               `json:"selected,omitempty"`
	Reason     string               `json:"reason,omitempty"`
	Candidates []string             `json:"candidates,omitempty"`
	Entries    []inspectEntryReport `json:"entries,omitempty"`
}

type inspectEntryReport struct {
	Identity         string `json:"identity"`
	Class            string `json:"class"`
	TargetCompatible bool   `json:"target_compatible"`
	Runnable         bool   `json:"runnable"`
	Eligible         bool   `json:"eligible"`
	Selected         bool   `json:"selected"`
}

type inspectIntegrityReport struct {
	// DownloadSHA256 and InstalledSHA256 are the processing digests the shared
	// resolver computed for the downloaded and installed bytes.
	DownloadSHA256  string `json:"download_sha256,omitempty"`
	InstalledSHA256 string `json:"installed_sha256,omitempty"`
	UnchangedBytes  bool   `json:"unchanged_bytes"`
	// Download and Installed are the provider's structured integrity
	// decisions, matching the records installation would persist.
	Download  *config.IntegrityRecord `json:"download,omitempty"`
	Installed *config.IntegrityRecord `json:"installed,omitempty"`
}

func buildInspectReport(source, providerID string, file *providers.File, fetchErr error) inspectReport {
	report := inspectReport{
		SchemaVersion: inspectSchemaVersion,
		Source:        inspectSourceReport{URL: redactURL(source), Provider: providerID},
		Status:        inspectStatusFailed,
	}

	var evidence *assets.ArtifactEvidence
	if file != nil {
		evidence = file.Evidence
		report.Source.Version = file.Version
		report.Artifact = &inspectArtifactReport{
			Name:        file.Name,
			SourceAsset: file.SourceAsset,
			PackagePath: file.PackagePath,
		}
	}
	if evidence == nil {
		evidence = assets.EvidenceFromError(fetchErr)
	}
	report.applyEvidence(evidence)
	report.applyProviderIntegrity(file)

	switch {
	case fetchErr == nil:
		report.Status = inspectStatusResolved
	case report.Reason != "":
		report.Status = inspectStatusUnresolved
	default:
		report.Error = redactText(fetchErr.Error())
	}
	return report
}

func (r *inspectReport) applyEvidence(evidence *assets.ArtifactEvidence) {
	if evidence == nil {
		return
	}

	if len(evidence.Release.Candidates) > 0 || evidence.Release.Selected != "" ||
		evidence.Release.Reason != "" || evidence.Release.PersistedReason != "" {
		release := &inspectReleaseReport{
			Selected:        evidence.Release.Selected,
			Reason:          string(evidence.Release.Reason),
			PersistedReason: string(evidence.Release.PersistedReason),
			Ambiguous:       evidence.Release.Ambiguous,
		}
		for _, decision := range evidence.Release.Candidates {
			release.Candidates = append(release.Candidates, inspectCandidateReport{
				ID:         decision.Candidate.ID,
				Product:    decision.Candidate.Product,
				Format:     string(decision.Candidate.Format),
				OS:         decision.Candidate.Target.OS,
				Arch:       decision.Candidate.Target.Architecture,
				ABI:        decision.Candidate.Target.ABI,
				CPUVariant: decision.Candidate.Target.CPUVariant,
				Eligible:   decision.Eligible,
				Selected:   decision.Selected,
			})
		}
		r.Release = release
	}

	if len(evidence.Archive.Entries) > 0 || evidence.Archive.Selected != "" ||
		evidence.Archive.Reason != "" || len(evidence.Archive.Candidates) > 0 {
		archive := &inspectArchiveReport{
			Selected:   evidence.Archive.Selected,
			Reason:     string(evidence.Archive.Reason),
			Candidates: evidence.Archive.Candidates,
		}
		for _, entry := range evidence.Archive.Entries {
			archive.Entries = append(archive.Entries, inspectEntryReport{
				Identity:         entry.Identity,
				Class:            entry.Class,
				TargetCompatible: entry.TargetCompatible,
				Runnable:         entry.Runnable,
				Eligible:         entry.Eligible,
				Selected:         entry.Selected,
			})
		}
		r.Archive = archive
	}

	r.Transformations = append(r.Transformations, evidence.Transformations...)

	if evidence.Integrity != (assets.ArtifactIntegrityEvidence{}) {
		r.Integrity = &inspectIntegrityReport{
			DownloadSHA256:  evidence.Integrity.DownloadSHA256,
			InstalledSHA256: evidence.Integrity.InstalledSHA256,
			UnchangedBytes:  evidence.Integrity.UnchangedBytes,
		}
	}

	r.Reason = inspectReason(evidence)
}

func (r *inspectReport) applyProviderIntegrity(file *providers.File) {
	if file == nil {
		return
	}
	download := inspectIntegrityRecord(file.DownloadIntegrity)
	installed := inspectIntegrityRecord(file.InstalledIntegrity)
	if download == nil && installed == nil {
		return
	}
	if r.Integrity == nil {
		r.Integrity = &inspectIntegrityReport{}
	}
	r.Integrity.Download = download
	r.Integrity.Installed = installed
}

func inspectIntegrityRecord(record *config.IntegrityRecord) *config.IntegrityRecord {
	decision := config.CloneIntegrityRecord(record)
	if decision == nil {
		return nil
	}
	decision.Source = redactText(decision.Source)
	return decision
}

func inspectReason(evidence *assets.ArtifactEvidence) string {
	switch {
	case evidence.Release.Reason != "":
		return string(evidence.Release.Reason)
	case evidence.Release.PersistedReason != "":
		return string(evidence.Release.PersistedReason)
	default:
		return string(evidence.Archive.Reason)
	}
}

// inspectURLPattern finds URLs of any scheme in diagnostic text, since an
// error can quote a source such as docker:// or goinstall:// that carries
// credentials.
var inspectURLPattern = sync.OnceValue(func() *regexp.Regexp {
	pattern, err := xurls.StrictMatchingScheme(`[a-zA-Z][a-zA-Z0-9+.\-]*://`)
	if err != nil {
		panic(err)
	}
	return pattern
})

// inspectRedactedError preserves a returned error's identity while exposing
// only a redacted message, so diagnostics cannot leak URL secrets.
type inspectRedactedError struct{ err error }

func (e *inspectRedactedError) Error() string { return redactText(e.err.Error()) }
func (e *inspectRedactedError) Unwrap() error { return e.err }

func redactInspectError(err error) error {
	if err == nil {
		return nil
	}
	if redacted := redactText(err.Error()); redacted == err.Error() {
		return err
	}
	return &inspectRedactedError{err: err}
}

// redactText removes credentials and signed query/fragment data from any URL
// embedded in a diagnostic string.
func redactText(text string) string {
	if text == "" {
		return ""
	}
	return inspectURLPattern().ReplaceAllStringFunc(text, redactURL)
}

// redactURL strips userinfo, query, and fragment material from a single URL or
// URL-like source. net/url's Redacted is not enough: it keeps the username,
// query and fragment, where signed download URLs carry their secrets. Invalid
// inputs fall back to cutting at the first query or fragment marker.
func redactURL(raw string) string {
	// A bare "user:pass@host/path" parses as scheme "user" with an opaque body,
	// so strip that userinfo before parsing.
	if !strings.Contains(raw, "://") {
		if at := strings.IndexByte(raw, '@'); at >= 0 {
			if slash := strings.IndexByte(raw, '/'); slash == -1 || at < slash {
				raw = raw[at+1:]
			}
		}
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		if i := strings.IndexAny(raw, "?#"); i >= 0 {
			raw = raw[:i]
		}
		return raw
	}
	parsed.User = nil
	parsed.RawQuery = ""
	parsed.ForceQuery = false
	parsed.Fragment = ""
	parsed.RawFragment = ""
	return parsed.String()
}
