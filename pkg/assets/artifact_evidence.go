package assets

import (
	"errors"
)

// ArtifactEvidence is a read-only record of the identity and processing
// decisions the shared artifact resolver made for one artifact. It is produced
// by the same resolution and processing calls used for installation, so it
// reports those decisions without ranking, validating, or downloading anything
// a second time.
type ArtifactEvidence struct {
	Release         ReleaseEvidence
	Archive         ArchiveEvidence
	Transformations []string
	Integrity       ArtifactIntegrityEvidence
}

// ReleaseEvidence records how described release candidates were accepted or
// rejected. Reason and PersistedReason are populated only when no candidate
// could be selected, using the existing typed resolver reasons.
type ReleaseEvidence struct {
	Candidates      []ReleaseCandidateDecision
	Selected        string
	Reason          ReleaseCandidateResolutionReason
	PersistedReason PersistedSelectionReason
	// Ambiguous lists the sorted candidate identities involved in an
	// unresolved product, variant, or persisted-selection failure.
	Ambiguous []string
}

// ReleaseCandidateDecision pairs one described release candidate with the
// resolver's outcome. The embedded candidate carries the product, target, CPU
// variant, and package-format facts that led to the decision.
type ReleaseCandidateDecision struct {
	Candidate ReleaseCandidate
	Eligible  bool
	Selected  bool
}

// ArchiveEvidence records every member of the owned artifact inventory and the
// member the resolver selected. Reason and Candidates are populated only when
// member selection failed.
type ArchiveEvidence struct {
	Entries    []ArchiveMemberDecision
	Selected   string
	Reason     ArchiveMemberResolutionReason
	Candidates []string
}

type ArchiveMemberDecision struct {
	Identity         string
	Class            string
	TargetCompatible bool
	Runnable         bool
	Eligible         bool
	Selected         bool
}

// ArtifactIntegrityEvidence holds the digests of the downloaded bytes and of
// the bytes handed to the installer. UnchangedBytes is true when processing
// passed the download through untransformed.
type ArtifactIntegrityEvidence struct {
	DownloadSHA256  string
	InstalledSHA256 string
	UnchangedBytes  bool
}

// Evidence returns the resolver and processing decisions recorded for this
// filter. It returns nil when nothing has been recorded.
func (f *Filter) Evidence() *ArtifactEvidence {
	return f.evidence
}

// EvidenceFromError returns the typed artifact evidence associated with a
// resolver failure. Failures surfaced by the shared filter carry the full
// recorded evidence; bare typed resolution errors fall back to the release,
// persisted-selection, or archive reason they identify.
func EvidenceFromError(err error) *ArtifactEvidence {
	if err == nil {
		return nil
	}
	var carrier interface {
		artifactEvidence() *ArtifactEvidence
	}
	if errors.As(err, &carrier) {
		if evidence := carrier.artifactEvidence(); evidence != nil {
			return evidence
		}
	}
	return failureEvidence(err)
}

// evidenceError attaches the filter's recorded decisions to a resolver failure
// without changing the wrapped error's message or identity.
type evidenceError struct {
	err      error
	evidence *ArtifactEvidence
}

func (e *evidenceError) Error() string { return e.err.Error() }
func (e *evidenceError) Unwrap() error { return e.err }

func (e *evidenceError) artifactEvidence() *ArtifactEvidence { return e.evidence }

// attachEvidence wraps err with the decisions recorded so far. It returns err
// unchanged when nothing has been recorded, so unsupported failures keep their
// original identity.
func (f *Filter) attachEvidence(err error) error {
	if err == nil {
		return nil
	}
	evidence := f.Evidence()
	if evidence == nil {
		return err
	}
	return &evidenceError{err: err, evidence: evidence}
}

// failureEvidence is the fallback for failures that do not carry filter
// evidence: it maps the bare typed resolution errors to their stable reasons.
func failureEvidence(err error) *ArtifactEvidence {
	if reason, persisted, ambiguous, ok := releaseFailureFacts(err); ok {
		return &ArtifactEvidence{Release: ReleaseEvidence{
			Reason:          reason,
			PersistedReason: persisted,
			Ambiguous:       ambiguous,
		}}
	}
	if reason, candidates, ok := archiveFailureFacts(err); ok {
		return &ArtifactEvidence{Archive: ArchiveEvidence{Reason: reason, Candidates: candidates}}
	}
	return nil
}

func releaseFailureFacts(err error) (reason ReleaseCandidateResolutionReason, persisted PersistedSelectionReason, ambiguous []string, ok bool) {
	var resolutionErr *ReleaseCandidateResolutionError
	if errors.As(err, &resolutionErr) {
		return resolutionErr.Reason, "", resolutionErr.Candidates, true
	}
	var persistedErr *PersistedSelectionError
	if errors.As(err, &persistedErr) {
		if persistedErr.Selection != "" {
			ambiguous = []string{persistedErr.Selection}
		}
		return "", persistedErr.Reason, ambiguous, true
	}
	return "", "", nil, false
}

func archiveFailureFacts(err error) (ArchiveMemberResolutionReason, []string, bool) {
	var archiveErr *ArchiveMemberResolutionError
	if errors.As(err, &archiveErr) {
		return archiveErr.Reason, archiveErr.Candidates, true
	}
	return "", nil, false
}

func (f *Filter) evidenceRecord() *ArtifactEvidence {
	if f.evidence == nil {
		f.evidence = &ArtifactEvidence{}
	}
	return f.evidence
}

// recordReleaseResolution annotates every described candidate with the
// eligibility already computed by resolution. It never reranks; the selected
// candidate and eligible set come directly from the resolution result.
func (f *Filter) recordReleaseResolution(candidates []ReleaseCandidate, resolution *releaseCandidateResolution) {
	eligible := make(map[string]struct{}, len(resolution.EligibleCandidates))
	for _, candidate := range resolution.EligibleCandidates {
		eligible[candidate.ID] = struct{}{}
	}
	decisions := make([]ReleaseCandidateDecision, 0, len(candidates))
	for _, candidate := range candidates {
		_, ok := eligible[candidate.ID]
		decisions = append(decisions, ReleaseCandidateDecision{
			Candidate: candidate,
			Eligible:  ok,
			Selected:  candidate.ID == resolution.Candidate.ID,
		})
	}
	f.evidenceRecord().Release = ReleaseEvidence{Candidates: decisions, Selected: resolution.Candidate.ID}
}

func (f *Filter) recordReleaseFailure(candidates []ReleaseCandidate, err error) {
	release := ReleaseEvidence{Candidates: make([]ReleaseCandidateDecision, 0, len(candidates))}
	for _, candidate := range candidates {
		release.Candidates = append(release.Candidates, ReleaseCandidateDecision{Candidate: candidate})
	}
	release.Reason, release.PersistedReason, release.Ambiguous, _ = releaseFailureFacts(err)
	f.evidenceRecord().Release = release
}

// completeReleaseSelection reconciles the recorded release decision with the
// asset the command will actually use, including interactive fallback paths
// that recovered after an initial ambiguity.
func (f *Filter) completeReleaseSelection(identity string) {
	release := &f.evidenceRecord().Release
	release.Selected = identity
	release.Reason = ""
	release.PersistedReason = ""
	release.Ambiguous = nil
	for index := range release.Candidates {
		selected := release.Candidates[index].Candidate.ID == identity
		release.Candidates[index].Selected = selected
		if selected {
			release.Candidates[index].Eligible = true
		}
	}
}

// recordArchiveInventory snapshots the owned inventory after eligibility facts
// have been recorded, before any member is selected or prompted for.
func (f *Filter) recordArchiveInventory(inventory *artifactInventory) {
	entries := make([]ArchiveMemberDecision, 0, len(inventory.entries))
	for _, entry := range inventory.entries {
		entries = append(entries, ArchiveMemberDecision{
			Identity:         entry.identity,
			Class:            entry.class.String(),
			TargetCompatible: entry.targetCompatible,
			Runnable:         entry.runnable,
			Eligible:         isEligibleArchiveMember(entry),
		})
	}
	f.evidenceRecord().Archive = ArchiveEvidence{Entries: entries}
}

func (f *Filter) recordArchiveFailure(err error) {
	reason, candidates, ok := archiveFailureFacts(err)
	if !ok {
		return
	}
	archive := &f.evidenceRecord().Archive
	archive.Reason = reason
	archive.Candidates = candidates
}

func (f *Filter) setArchiveSelection(identity string) {
	archive := &f.evidenceRecord().Archive
	archive.Selected = identity
	archive.Reason = ""
	archive.Candidates = nil
	for index := range archive.Entries {
		archive.Entries[index].Selected = archive.Entries[index].Identity == identity
	}
}

func (f *Filter) recordTransformation(format artifactFormat) {
	evidence := f.evidenceRecord()
	evidence.Transformations = append(evidence.Transformations, string(format))
}

func (f *Filter) recordProcessingIntegrity(final *finalFile) {
	f.evidenceRecord().Integrity = ArtifactIntegrityEvidence{
		DownloadSHA256:  final.DownloadSHA256,
		InstalledSHA256: final.InstalledSHA256,
		UnchangedBytes:  final.UnchangedBytes,
	}
}

func (c artifactEntryClass) String() string {
	switch c {
	case artifactEntryExecutable:
		return "executable"
	case artifactEntryCompletion:
		return "completion"
	case artifactEntryIgnored:
		return "ignored"
	default:
		return "unknown"
	}
}
