package assets

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/aaronflorey/bin/pkg/systempackage"
)

// maxSymlinkTargetBytes bounds the target read from a ZIP symbolic link.
const maxSymlinkTargetBytes = 4096

// ExtractAppBundle unpacks the macOS app archive at archivePath (a tar,
// optionally gzip, xz, bzip2 or zstandard compressed, or a ZIP) into the existing
// directory dest and returns the name of its single top-level ".app" bundle.
//
// Every member name goes through the same validation as release archives, so
// absolute paths, ".." components and duplicates are rejected. Members outside
// the bundle (a README, "__MACOSX") are skipped. Symbolic links must stay
// inside the bundle and nothing is written through one; hard links and special
// files are rejected. The download, entry and expansion budgets of release
// archives apply.
func ExtractAppBundle(archivePath, dest string) (string, error) {
	file, format, err := openPayload(archivePath)
	if err != nil {
		return "", err
	}
	defer file.Close()

	tracker := newArtifactBudgetTracker(artifactProcessingBudgets)
	extractor := &bundleExtractor{dest: dest, tracker: tracker}
	switch format {
	case artifactFormatZip:
		err = walkZip(file, extractor.extract)
	case artifactFormatTar:
		err = walkTar(file, extractor.extract)
	case artifactFormatGzip, artifactFormatXz, artifactFormatBzip2, artifactFormatZstandard:
		err = extractor.extractCompressedTar(format, file)
	default:
		err = fmt.Errorf("%w: %s is not a tar or zip archive", ErrNoCompatibleFiles, format)
	}
	if err != nil {
		return "", err
	}
	if extractor.bundle == "" {
		return "", fmt.Errorf("%w: archive does not contain a top-level .app bundle", ErrNoCompatibleFiles)
	}
	return extractor.bundle, nil
}

type bundleExtractor struct {
	dest    string
	tracker *artifactBudgetTracker
	// bundle is the top-level ".app" directory name seen so far.
	bundle string
}

func (e *bundleExtractor) extractCompressedTar(format artifactFormat, r io.Reader) error {
	if err := e.tracker.enterArchive(); err != nil {
		return err
	}
	decoded, members, err := newDecoder(format, r)
	if err != nil {
		return err
	}
	defer decoded.Close()
	payload := bufio.NewReader(&payloadBudgetReader{reader: decoded, tracker: e.tracker})
	header, err := payload.Peek(sniffSize)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if inner := sniffArtifactFormat(header); inner != artifactFormatTar {
		return fmt.Errorf("%w: compressed payload is %s, not a tar archive", ErrNoCompatibleFiles, inner)
	}
	if err := walkTar(payload, e.extract); err != nil {
		return err
	}
	return members.rejectExtraMembers(true)
}

// extract validates one member and writes it below dest when it belongs to the
// app bundle.
func (e *bundleExtractor) extract(member archiveEntry) error {
	if err := e.tracker.visitArchiveEntry(); err != nil {
		return err
	}
	body := &entryBudgetReader{reader: member.body, tracker: e.tracker}
	identity, err := normalizeArtifactMemberIdentity(member.name)
	if errors.Is(err, errArchiveRootMember) {
		_, err = io.Copy(io.Discard, body)
		return err
	}
	if err != nil {
		return err
	}
	components := strings.Split(identity, "/")
	if systempackage.TrimAppSuffix(components[0]) == components[0] {
		_, err = io.Copy(io.Discard, body)
		return err
	}
	if e.bundle != "" && components[0] != e.bundle {
		return fmt.Errorf("%w: archive contains more than one app bundle (%s, %s)", ErrNoCompatibleFiles, e.bundle, components[0])
	}
	e.bundle = components[0]

	switch {
	case member.hardLink:
		return fmt.Errorf("%w: archive member %q is a hard link", ErrNoCompatibleFiles, identity)
	case member.dir:
		_, err = e.prepareDir(components)
		return err
	case member.mode&fs.ModeSymlink != 0:
		return e.writeSymlink(identity, components, member, body)
	case member.regular:
		return e.writeFile(identity, components, member.mode, body)
	default:
		return fmt.Errorf("%w: archive member %q is not a file, directory or symbolic link", ErrNoCompatibleFiles, identity)
	}
}

// prepareDir creates the directories of components below dest, one level at a
// time so that a symbolic link planted earlier in the archive is never
// followed, and returns the path of the last one.
func (e *bundleExtractor) prepareDir(components []string) (string, error) {
	current := e.dest
	for _, component := range components {
		current = filepath.Join(current, component)
		info, err := os.Lstat(current)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if err := os.Mkdir(current, 0o755); err != nil {
				return "", err
			}
		case err != nil:
			return "", err
		case !info.IsDir():
			return "", fmt.Errorf("%w: archive member path %q crosses a file or symbolic link", ErrNoCompatibleFiles, strings.Join(components, "/"))
		}
	}
	return current, nil
}

func (e *bundleExtractor) writeFile(identity string, components []string, mode fs.FileMode, body io.Reader) error {
	parent, err := e.prepareDir(components[:len(components)-1])
	if err != nil {
		return err
	}
	perm := fs.FileMode(0o644)
	if mode&0o111 != 0 {
		perm = 0o755
	}
	out, err := os.OpenFile(filepath.Join(parent, components[len(components)-1]), os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%w: %q", errDuplicateArtifactMember, identity)
	}
	if err != nil {
		return err
	}
	_, err = io.Copy(out, body)
	return errors.Join(err, out.Close())
}

func (e *bundleExtractor) writeSymlink(identity string, components []string, member archiveEntry, body io.Reader) error {
	target := member.linkTarget
	if target == "" { // ZIP stores the target as the member's content.
		content, err := io.ReadAll(io.LimitReader(body, maxSymlinkTargetBytes+1))
		if err != nil {
			return err
		}
		if len(content) > maxSymlinkTargetBytes {
			return fmt.Errorf("%w: symbolic link %q has an oversized target", ErrNoCompatibleFiles, identity)
		}
		target = string(content)
	}
	if err := validateBundleSymlink(components, target); err != nil {
		return fmt.Errorf("%w: symbolic link %q: %w", ErrNoCompatibleFiles, identity, err)
	}
	parent, err := e.prepareDir(components[:len(components)-1])
	if err != nil {
		return err
	}
	if err := os.Symlink(target, filepath.Join(parent, components[len(components)-1])); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%w: %q", errDuplicateArtifactMember, identity)
		}
		return err
	}
	return nil
}

// validateBundleSymlink requires a relative target that resolves inside the
// bundle. No member is ever written through a link, so each link resolves
// against its own lexical directory.
func validateBundleSymlink(components []string, target string) error {
	if target == "" || strings.ContainsAny(target, "\\\x00") || path.IsAbs(target) {
		return fmt.Errorf("target %q is not a relative path", target)
	}
	resolved := path.Join(path.Join(components[:len(components)-1]...), target)
	if resolved != components[0] && !strings.HasPrefix(resolved, components[0]+"/") {
		return fmt.Errorf("target %q leaves the app bundle", target)
	}
	return nil
}
