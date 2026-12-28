package assets

import (
	"archive/tar"
	"bufio"
	"compress/bzip2"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/aaronflorey/bin/pkg/binfs"
	"github.com/h2non/filetype/matchers"
	"github.com/klauspost/compress/zstd"
	"github.com/krolaw/zipstream"
	"github.com/ulikunitz/xz"
)

// artifactFormat names the container or compression of a payload. The names
// are recorded as transformation evidence.
type artifactFormat string

const (
	artifactFormatPlain     artifactFormat = "plain"
	artifactFormatTar       artifactFormat = "tar"
	artifactFormatZip       artifactFormat = "zip"
	artifactFormatGzip      artifactFormat = "gzip"
	artifactFormatXz        artifactFormat = "xz"
	artifactFormatBzip2     artifactFormat = "bzip2"
	artifactFormatZstandard artifactFormat = "zstandard"
)

// sniffSize covers the tar signature at offset 257.
const sniffSize = 512

// formatMatchers are tried in order against a payload header.
var formatMatchers = []struct {
	format  artifactFormat
	matches func([]byte) bool
}{
	{artifactFormatZstandard, matchers.Zst},
	{artifactFormatZip, matchers.Zip},
	{artifactFormatTar, matchers.Tar},
	{artifactFormatGzip, matchers.Archive[matchers.TypeGz]},
	{artifactFormatXz, matchers.Archive[matchers.TypeXz]},
	{artifactFormatBzip2, matchers.Archive[matchers.TypeBz2]},
}

func sniffArtifactFormat(header []byte) artifactFormat {
	for _, candidate := range formatMatchers {
		if candidate.matches(header) {
			return candidate.format
		}
	}
	return artifactFormatPlain
}

func unsupportedFormatError(format artifactFormat) error {
	return fmt.Errorf("%w: %s", errUnsupportedArtifactFormat, format)
}

// openPayload opens the staged payload at path and reports its format. The
// file is positioned at its start.
func openPayload(path string) (*os.File, artifactFormat, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, "", err
	}
	header := make([]byte, sniffSize)
	n, err := io.ReadFull(file, header)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		_ = file.Close()
		return nil, "", err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		_ = file.Close()
		return nil, "", err
	}
	return file, sniffArtifactFormat(header[:n]), nil
}

// extraction is the state of unpacking one artifact: every layer shares the
// staging directory, budgets, and inventory.
type extraction struct {
	filter    *Filter
	root      string
	download  string
	tracker   *artifactBudgetTracker
	inventory *artifactInventory
	// transformed reports whether any layer changed the downloaded bytes.
	transformed bool
	// ignoring marks layers below content that is not a candidate payload. They
	// are still read so identity collisions and budgets are enforced.
	ignoring bool
}

func (e *extraction) ignore() *extraction {
	ignoring := *e
	ignoring.ignoring = true
	return &ignoring
}

func (e *extraction) classify(name string) artifactEntryClass {
	if e.ignoring {
		return artifactEntryIgnored
	}
	return classifyArtifactEntry(name)
}

func (e *extraction) transform(format artifactFormat) {
	if e.ignoring {
		return
	}
	e.transformed = true
	e.filter.recordTransformation(format)
}

// collect inventories the staged payload at path, whose bytes were counted
// against the budgets when it was staged. The downloaded file itself is
// counted here when it turns out to be a plain payload.
func (e *extraction) collect(path, name, scope string) error {
	file, format, err := openPayload(path)
	if err != nil {
		return err
	}
	defer file.Close()

	if e.classify(name) == artifactEntryIgnored {
		entry, err := e.inventory.add(scope, name, artifactEntryIgnored, false)
		if err != nil {
			return err
		}
		return e.discard(&payloadBudgetReader{reader: file, tracker: e.tracker}, name, entry.identity)
	}
	if format != artifactFormatPlain {
		return e.collectFormat(format, file, name, scope)
	}

	if path == e.download {
		info, err := file.Stat()
		if err != nil {
			return err
		}
		if err := e.tracker.addPayloadLayerBytes(info.Size(), info.Size()); err != nil {
			return err
		}
	}
	entry, err := e.inventory.add(scope, name, e.classify(name), false)
	if err != nil {
		return err
	}
	entry.stagedPath = path
	return nil
}

// collectNested inventories a staged archive member that is itself an archive
// or compressed stream. Plain members are already inventoried.
func (e *extraction) collectNested(path, name, scope string) error {
	file, format, err := openPayload(path)
	if err != nil {
		return err
	}
	defer file.Close()
	if format == artifactFormatPlain {
		return nil
	}
	return e.collectFormat(format, file, name, scope)
}

// collectFormat inventories a non-plain payload read from r.
func (e *extraction) collectFormat(format artifactFormat, r io.Reader, name, scope string) error {
	switch format {
	case artifactFormatTar:
		e.transform(format)
		return e.collectArchive(func(visit func(archiveEntry) error) error { return walkTar(r, visit) }, scope)
	case artifactFormatZip:
		e.transform(format)
		return e.collectArchive(func(visit func(archiveEntry) error) error { return walkZip(r, visit) }, scope)
	case artifactFormatGzip, artifactFormatXz, artifactFormatBzip2, artifactFormatZstandard:
		return e.collectCompressed(format, r, name, scope)
	default:
		return unsupportedFormatError(format)
	}
}

// stage copies r into the staging directory. Callers wrap r in the budget
// reader that matches what the bytes are.
func (e *extraction) stage(r io.Reader) (string, error) {
	return binfs.CreateTempFrom(e.root, "entry-*", r)
}

// archiveEntry is one member of a tar or ZIP archive. body is valid only
// while the visit callback runs.
type archiveEntry struct {
	name    string
	dir     bool
	regular bool
	// mode carries the permission bits and file type of the member.
	mode fs.FileMode
	// linkTarget is where a symbolic link points. hardLink marks a tar hard
	// link, whose body is empty and whose target is another member.
	linkTarget string
	hardLink   bool
	body       io.Reader
}

func walkTar(r io.Reader, visit func(archiveEntry) error) error {
	tr := tar.NewReader(r)
	for {
		header, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		info := header.FileInfo()
		entry := archiveEntry{name: header.Name, dir: info.IsDir(), regular: info.Mode().IsRegular(), mode: info.Mode(), body: tr}
		switch header.Typeflag {
		case tar.TypeSymlink:
			entry.linkTarget = header.Linkname
		case tar.TypeLink:
			entry.hardLink = true
		}
		if err := visit(entry); err != nil {
			return err
		}
	}
}

// walkZip streams local headers so the entry budget applies before the
// archive is read further; the central directory of an untrusted ZIP can name
// millions of members that archive/zip would allocate up front.
func walkZip(r io.Reader, visit func(archiveEntry) error) error {
	zr := zipstream.NewReader(r)
	for {
		header, err := zr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		mode := header.Mode()
		if err := visit(archiveEntry{name: header.Name, dir: mode.IsDir(), regular: mode.IsRegular(), mode: mode, body: zr}); err != nil {
			return err
		}
	}
}

// collectArchive inventories every member of a tar or ZIP archive. Members
// that are archives themselves are inventoried under the member's identity.
func (e *extraction) collectArchive(walk func(visit func(archiveEntry) error) error, scope string) error {
	if err := e.tracker.enterArchive(); err != nil {
		return err
	}
	defer e.tracker.leaveArchive()
	return walk(func(member archiveEntry) error { return e.collectMember(member, scope) })
}

func (e *extraction) collectMember(member archiveEntry, scope string) error {
	if err := e.tracker.visitArchiveEntry(); err != nil {
		return err
	}
	class := e.classify(member.name)
	if member.dir {
		class = artifactEntryIgnored
	}
	entry, err := e.inventory.add(scope, member.name, class, true)
	body := &entryBudgetReader{reader: member.body, tracker: e.tracker}
	// An archive-root marker is benign: skip it but still read its body.
	if errors.Is(err, errArchiveRootMember) || (err == nil && !member.regular) {
		_, err = io.Copy(io.Discard, body)
		return err
	}
	if err != nil {
		return err
	}
	if entry.class == artifactEntryIgnored {
		return e.discard(body, member.name, entry.identity)
	}
	entry.stagedPath, err = e.stage(body)
	if err != nil {
		return err
	}
	if entry.class != artifactEntryExecutable {
		return nil
	}
	return e.collectNested(entry.stagedPath, member.name, entry.identity)
}

// discard reads content that is not a candidate payload, so archives inside it
// are still checked against the budgets and for identity collisions.
func (e *extraction) discard(r io.Reader, name, scope string) error {
	reader := bufio.NewReader(r)
	header, err := reader.Peek(sniffSize)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	format := sniffArtifactFormat(header)
	if format == artifactFormatPlain {
		_, err := io.Copy(io.Discard, reader)
		return err
	}
	return e.ignore().collectFormat(format, reader, name, scope)
}

// collectCompressed inventories the single payload inside a gzip, xz, bzip2 or
// zstandard stream, recursing when that payload is an archive.
func (e *extraction) collectCompressed(format artifactFormat, r io.Reader, name, scope string) error {
	e.transform(format)
	if err := e.tracker.enterArchive(); err != nil {
		return err
	}
	defer e.tracker.leaveArchive()

	decoded, members, err := newDecoder(format, r)
	if err != nil {
		return err
	}
	defer decoded.Close()
	decodedName := name
	if ext := filepath.Ext(name); slices.Contains(compressedArchiveSuffixes, strings.ToLower(ext)) {
		decodedName = strings.TrimSuffix(name, ext)
	}
	// A gzip header can carry the original filename, which identifies the payload.
	named := members != nil && members.firstName != ""
	if named {
		if decodedName, err = normalizeArtifactMemberIdentity(members.firstName); err != nil {
			return err
		}
	}
	if members != nil {
		members.firstIdentity = decodedName
	}
	payload := &payloadBudgetReader{reader: decoded, tracker: e.tracker}

	class := e.classify(decodedName)
	if class == artifactEntryIgnored {
		if named || !e.ignoring {
			entry, err := e.inventory.add(scope, decodedName, artifactEntryIgnored, false)
			if err != nil {
				return err
			}
			scope = entry.identity
		}
		if err := e.discard(payload, decodedName, scope); err != nil {
			return err
		}
		return members.rejectExtraMembers(false)
	}

	decodedPath, err := e.stage(payload)
	if err != nil {
		return err
	}
	if class == artifactEntryCompletion {
		entry, err := e.inventory.add(scope, decodedName, artifactEntryCompletion, false)
		if err != nil {
			return err
		}
		entry.stagedPath = decodedPath
		return members.rejectExtraMembers(false)
	}
	if members.hasExtraMembers() {
		// Chunked tarballs (pigz-style) concatenate unnamed members into one
		// stream. Anything else would hide a second payload behind the first.
		file, format, err := openPayload(decodedPath)
		if err != nil {
			return err
		}
		_ = file.Close()
		if format == artifactFormatPlain || members.namedExtra {
			return members.rejectExtraMembers(true)
		}
	}
	return e.collect(decodedPath, decodedName, scope)
}

// newDecoder returns a reader of the decompressed payload, which the caller
// closes. Gzip also returns its member walker.
func newDecoder(format artifactFormat, r io.Reader) (io.ReadCloser, *gzipMembers, error) {
	switch format {
	case artifactFormatGzip:
		members, err := newGzipMembers(r)
		if err != nil {
			return nil, nil, err
		}
		return io.NopCloser(members), members, nil
	case artifactFormatXz:
		decoded, err := xz.NewReader(r)
		if err != nil {
			return nil, nil, err
		}
		return io.NopCloser(decoded), nil, nil
	case artifactFormatZstandard:
		// A single decoder goroutine keeps reads of r on the caller's.
		decoded, err := zstd.NewReader(r, zstd.WithDecoderConcurrency(1))
		if err != nil {
			return nil, nil, err
		}
		return decoded.IOReadCloser(), nil, nil
	default:
		return io.NopCloser(bzip2.NewReader(r)), nil, nil
	}
}

// gzipMembers reads every member of a gzip stream as one payload. Release
// archives are single-member except for chunked tarballs, so the walker keeps
// what is needed to judge afterwards whether extra members are acceptable.
type gzipMembers struct {
	reader *bufio.Reader
	// current is nil once the stream is exhausted.
	current *gzip.Reader
	// firstName is the filename in the first member's header, "" when absent.
	firstName string
	// firstIdentity is the identity extra members must not repeat.
	firstIdentity string
	seen          map[string]struct{}
	extra         int
	namedExtra    bool
	unnamedExtra  bool
	duplicateErr  error
}

func newGzipMembers(r io.Reader) (*gzipMembers, error) {
	reader := bufio.NewReader(r)
	first, err := gzip.NewReader(reader)
	if err != nil {
		return nil, err
	}
	first.Multistream(false)
	return &gzipMembers{reader: reader, current: first, firstName: first.Name, seen: make(map[string]struct{})}, nil
}

func (g *gzipMembers) Read(p []byte) (int, error) {
	for g.current != nil {
		n, err := g.current.Read(p)
		if err != io.EOF {
			return n, err
		}
		if err := g.nextMember(); err != nil {
			return n, err
		}
		if n > 0 {
			return n, nil
		}
	}
	return 0, io.EOF
}

// nextMember advances to the following member, or ends the stream.
func (g *gzipMembers) nextMember() error {
	if err := g.current.Close(); err != nil {
		return err
	}
	g.current = nil
	if _, err := g.reader.Peek(1); err == io.EOF {
		return nil
	} else if err != nil {
		return err
	}
	next, err := gzip.NewReader(g.reader)
	if err != nil {
		return err
	}
	next.Multistream(false)
	g.extra++
	if next.Name == "" {
		g.unnamedExtra = true
	} else {
		g.namedExtra = true
		identity, err := normalizeArtifactMemberIdentity(next.Name)
		if err != nil {
			_ = next.Close()
			return err
		}
		_, repeated := g.seen[identity]
		if identity == g.firstIdentity || repeated {
			if g.duplicateErr == nil {
				g.duplicateErr = fmt.Errorf("%w: %q", errDuplicateArtifactMember, identity)
			}
		}
		g.seen[identity] = struct{}{}
	}
	g.current = next
	return nil
}

func (g *gzipMembers) hasExtraMembers() bool { return g != nil && g.extra > 0 }

// rejectExtraMembers reports why the extra members of a fully read stream are
// not acceptable. Unnamed extra members may only be joined when the payload is
// an archive, so unnamedAllowed tells whether the caller already established
// that; otherwise an unnamed extra member repeats the first member's identity.
func (g *gzipMembers) rejectExtraMembers(unnamedAllowed bool) error {
	switch {
	case !g.hasExtraMembers():
		return nil
	case g.duplicateErr != nil:
		return g.duplicateErr
	case !unnamedAllowed && g.unnamedExtra:
		return fmt.Errorf("%w: %q", errDuplicateArtifactMember, g.firstIdentity)
	default:
		return fmt.Errorf("%w: concatenated gzip members", errUnsupportedArtifactFormat)
	}
}
