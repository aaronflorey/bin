package assets

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"testing"

	"github.com/aaronflorey/bin/pkg/digest"
)

// alpineSegment writes files as a tar stream without end-of-archive blocks,
// gzip-compressed as its own member, the way an Alpine .apk is laid out.
func alpineSegment(t *testing.T, files map[string][]byte, endOfArchive bool) []byte {
	t.Helper()
	var tarball bytes.Buffer
	writer := tar.NewWriter(&tarball)
	for name, body := range files {
		if err := writer.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if endOfArchive {
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
	} else if err := writer.Flush(); err != nil {
		t.Fatal(err)
	}
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	if _, err := gz.Write(tarball.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return compressed.Bytes()
}

func TestProcessReaderPassesSystemPackagesThroughUnchanged(t *testing.T) {
	var apk []byte
	apk = append(apk, alpineSegment(t, map[string][]byte{".SIGN.RSA.key.pub": []byte("sig")}, false)...)
	apk = append(apk, alpineSegment(t, map[string][]byte{".PKGINFO": []byte("pkgname = tool\n")}, false)...)
	apk = append(apk, alpineSegment(t, map[string][]byte{"usr/bin/tool": []byte("#!/bin/sh\necho hi\n")}, true)...)
	wantSHA := digest.Bytes(apk)

	filter := NewFilter(&FilterOpts{Kinds: SystemPackageKinds, PackageType: "apk", NonInteractive: true})
	final, err := filter.ProcessReader("tool-1.0.0-r0.apk", int64(len(apk)), bytes.NewReader(apk), wantSHA)
	if err != nil {
		t.Fatalf("ProcessReader() = %v, want the package passed through", err)
	}
	staged := final.Source.(removeOnClose).Name()
	got, err := io.ReadAll(final.Source)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, apk) {
		t.Fatalf("payload changed: got %d bytes, want the original %d", len(got), len(apk))
	}
	if final.Name != "tool-1.0.0-r0.apk" || final.PackagePath != "" || !final.UnchangedBytes {
		t.Fatalf("final = %+v", final)
	}
	if evidence := filter.Evidence(); evidence == nil || evidence.Integrity.DownloadSHA256 != wantSHA || evidence.Integrity.InstalledSHA256 != wantSHA || !evidence.Integrity.UnchangedBytes {
		t.Fatalf("integrity evidence = %+v, want unchanged payload with digest %s", evidence, wantSHA)
	}

	if err := final.Source.(io.Closer).Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(staged); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("staged download survived Close: %v", err)
	}
}

func TestProcessReaderVerifiesSystemPackageChecksum(t *testing.T) {
	payload := []byte("not really a deb")
	filter := NewFilter(&FilterOpts{Kinds: SystemPackageKinds, NonInteractive: true})
	_, err := filter.ProcessReader("tool_1.0_amd64.deb", int64(len(payload)), bytes.NewReader(payload), "0000")
	if !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("ProcessReader() error = %v, want checksum mismatch", err)
	}
}
