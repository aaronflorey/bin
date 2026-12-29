package assets

import (
	"errors"
	"fmt"
	"slices"

	"github.com/aaronflorey/bin/pkg/config"
)

// ErrUnavailablePersistedSelection indicates that a previously selected
// product, target, variant, or archive member is absent from this release.
var ErrUnavailablePersistedSelection = errors.New("unavailable persisted selection")

// PersistedSelectionReason identifies which persisted constraint is absent.
type PersistedSelectionReason string

const (
	PersistedSelectionProduct PersistedSelectionReason = "product_unavailable"
	PersistedSelectionTarget  PersistedSelectionReason = "target_unavailable"
	PersistedSelectionVariant PersistedSelectionReason = "variant_unavailable"
	PersistedSelectionMember  PersistedSelectionReason = "member_unavailable"
)

// PersistedSelectionError is a stable failure for an unavailable descriptor
// constraint. It intentionally does not permit ranking a different build.
type PersistedSelectionError struct {
	Reason    PersistedSelectionReason
	Selection string
}

func (e *PersistedSelectionError) Error() string {
	if e.Selection == "" {
		return string(e.Reason)
	}
	return fmt.Sprintf("%s: %s", e.Reason, e.Selection)
}

func (e *PersistedSelectionError) Unwrap() error { return ErrUnavailablePersistedSelection }

// resolvePersistedSelection applies descriptor constraints before ordinary
// release resolution, using the same target compatibility rules as installation.
// CPU and build variants remain deliberate choices and must be present.
func resolvePersistedSelection(candidates []ReleaseCandidate, request releaseCandidateResolutionRequest, descriptor *config.SelectionDescriptor) (*releaseCandidateResolution, error) {
	if descriptor == nil {
		return resolveReleaseCandidate(candidates, request)
	}
	if descriptor.LogicalProduct != "" {
		request.Product = descriptor.LogicalProduct
		if !hasReleaseProduct(candidates, descriptor.LogicalProduct) {
			return nil, persistedSelectionError(PersistedSelectionProduct, descriptor.LogicalProduct)
		}
	}
	if descriptor.ArchiveMember != "" {
		// Prefer recognizable tar/ZIP candidates, but retain opaque names because
		// payload bytes, not filename extensions, establish member traversal.
		request.PackagePreferences = append(availableMemberArchiveFormats(candidates), request.PackagePreferences...)
	}
	if descriptor.Target != nil {
		constraints := selectionTarget(descriptor.Target)
		candidates = candidatesWithPersistedTarget(candidates, constraints)
		if len(candidates) == 0 {
			reason := PersistedSelectionTarget
			if descriptor.Target.CPUVariant != "" {
				reason = PersistedSelectionVariant
			}
			return nil, persistedSelectionError(reason, descriptorTargetSelection(descriptor.Target))
		}
	}
	if descriptor.Variant != nil {
		matched := make([]ReleaseCandidate, 0, len(candidates))
		for _, candidate := range candidates {
			if candidate.Variant == *descriptor.Variant {
				matched = append(matched, candidate)
			}
		}
		if len(matched) == 0 {
			return nil, persistedSelectionError(PersistedSelectionVariant, *descriptor.Variant)
		}
		candidates = matched
	}
	resolution, err := resolveReleaseCandidate(candidates, request)
	if err != nil && (errors.Is(err, errNoEligibleReleaseCandidate) || errors.Is(err, errIncompatibleReleaseTarget)) {
		reason := PersistedSelectionTarget
		selection := ""
		if descriptor.Target != nil {
			selection = descriptorTargetSelection(descriptor.Target)
			if descriptor.Target.CPUVariant != "" {
				reason = PersistedSelectionVariant
			}
		}
		return nil, persistedSelectionError(reason, selection)
	}
	return resolution, err
}

// DeriveSelectionDescriptor derives portable intent only from parsed release
// facts and a validated archive-member identity. It never uses a remote name
// or raw source filename itself as a descriptor value.
func DeriveSelectionDescriptor(binary *config.Binary) *config.SelectionDescriptor {
	if binary == nil {
		return nil
	}
	descriptor := selectionDescriptorForCandidate(describeReleaseCandidate(&Asset{Name: binary.SourceAsset}, ""))
	if isMemberArchiveAsset(binary.SourceAsset) && binary.PackagePath != "" {
		if member, err := normalizeArtifactMemberIdentity(binary.PackagePath); err == nil {
			if descriptor == nil {
				descriptor = &config.SelectionDescriptor{}
			}
			descriptor.ArchiveMember = normalizeArchiveMemberForProduct(member, descriptor.LogicalProduct)
		}
	}
	return descriptor
}

// StoredSelectionDescriptor returns a cloned recorded descriptor or derives
// one for a legacy record. The product, target and variant of a recorded
// source asset are derived data: they are read again under the current naming
// rules, so a descriptor stored by an earlier version keeps matching the
// releases it was recorded for. It repairs the old raw-payload descriptor shape
// where the outer asset name was mistakenly persisted as an archive member.
func StoredSelectionDescriptor(binary *config.Binary) *config.SelectionDescriptor {
	if binary == nil || binary.SelectionIntent == nil {
		return DeriveSelectionDescriptor(binary)
	}
	descriptor := config.CloneSelectionDescriptor(binary.SelectionIntent)
	if binary.SourceAsset != "" {
		candidate := describeReleaseCandidate(&Asset{Name: binary.SourceAsset}, "")
		if product := canonicalProduct(candidate.Product); product != "" {
			descriptor.LogicalProduct = product
		}
		if derived := selectionDescriptorForCandidate(candidate); derived != nil {
			descriptor.Target = derived.Target
		}
		descriptor.Variant = &candidate.Variant
	}
	if !binary.IsSystemPackage() && binary.PackagePath == "" && !isArchiveAsset(binary.SourceAsset) {
		if source, err := normalizeArtifactMemberIdentity(binary.SourceAsset); err == nil && descriptor.ArchiveMember == normalizeArchiveMemberVersionWrapper(source) {
			descriptor.ArchiveMember = ""
		}
	}
	return descriptor
}

func selectionDescriptorForCandidate(candidate ReleaseCandidate) *config.SelectionDescriptor {
	target, valid := mergedCandidateTarget(candidate)
	if !valid {
		return nil
	}
	descriptor := &config.SelectionDescriptor{LogicalProduct: canonicalProduct(candidate.Product)}
	descriptor.Target = descriptorTarget(target)
	if descriptor.LogicalProduct == "" && descriptor.Target == nil {
		return nil
	}
	descriptor.Variant = &candidate.Variant
	return descriptor
}

func descriptorTarget(target ReleaseTarget) *config.SelectionTarget {
	result := &config.SelectionTarget{
		OS:           singleCanonicalValue(target.OS, canonicalOS),
		Architecture: singleCanonicalValue(target.Architecture, canonicalArchitecture),
		ABI:          singleCanonicalValue(target.ABI, canonicalABI),
		CPUVariant:   singleCanonicalValue(target.CPUVariant, canonicalCPUVariant),
	}
	if *result == (config.SelectionTarget{}) {
		return nil
	}
	return result
}

func selectionTarget(target *config.SelectionTarget) ReleaseTarget {
	return ReleaseTarget{OS: []string{target.OS}, Architecture: []string{target.Architecture}, ABI: []string{target.ABI}, CPUVariant: []string{target.CPUVariant}}
}

func candidatesWithPersistedTarget(candidates []ReleaseCandidate, target ReleaseTarget) []ReleaseCandidate {
	matched := make([]ReleaseCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		actual, valid := mergedCandidateTarget(candidate)
		if valid && persistedTargetMatches(actual, target) {
			matched = append(matched, candidate)
		}
	}
	return matched
}

// persistedTargetMatches requires every fact the descriptor recorded. Unlike
// release resolution, a recorded CPU variant must be present in the candidate.
func persistedTargetMatches(actual, required ReleaseTarget) bool {
	requestedVariants := canonicalValues(required.CPUVariant, canonicalCPUVariant)
	return platformFactsMatch(actual, required) &&
		(len(requestedVariants) == 0 || hasCommonKey(requestedVariants, canonicalValues(actual.CPUVariant, canonicalCPUVariant)))
}

func singleCanonicalValue(values []string, canonical func(string) string) string {
	canonicalized := canonicalValues(values, canonical)
	if len(canonicalized) != 1 {
		return ""
	}
	for value := range canonicalized {
		return value
	}
	return ""
}

func descriptorTargetSelection(target *config.SelectionTarget) string {
	return target.OS + "/" + target.Architecture + "/" + target.ABI + "/" + target.CPUVariant
}

func persistedSelectionError(reason PersistedSelectionReason, selection string) error {
	return &PersistedSelectionError{Reason: reason, Selection: selection}
}

func isArchiveAsset(name string) bool {
	return releaseAssetFormat(normalizedAssetBasename(name)) != "standalone"
}

// memberArchiveFormats lists the archive formats whose members can be
// selected, in order of preference.
var memberArchiveFormats = []ReleasePackageFormat{"tar.gz", "tar.xz", "tar.bz2", "tar.zst", "tar", "tgz", "zip"}

func isMemberArchiveAsset(name string) bool {
	return slices.Contains(memberArchiveFormats, ReleasePackageFormat(releaseAssetFormat(normalizedAssetBasename(name))))
}

// availableMemberArchiveFormats returns the member archive formats present among
// candidates, in preference order.
func availableMemberArchiveFormats(candidates []ReleaseCandidate) []ReleasePackageFormat {
	return slices.DeleteFunc(slices.Clone(memberArchiveFormats), func(format ReleasePackageFormat) bool {
		return !slices.ContainsFunc(candidates, func(candidate ReleaseCandidate) bool { return candidate.Format == format })
	})
}
