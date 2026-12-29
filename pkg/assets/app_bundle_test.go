package assets

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type bundleMember struct {
	name     string
	body     string
	mode     int64
	typeflag byte
	link     string
}

func TestExplicitAppProcessingValidatesGenericArchiveWithoutChangingPayload(t *testing.T) {
	archive := gzipBytes(t, tarMembers(t, kensakuBundle...))
	result, err := NewFilter(&FilterOpts{PackageType: "app", NonInteractive: true}).ProcessReader("kensaku.tar.gz", int64(len(archive)), bytes.NewReader(archive), "")
	if err != nil {
		t.Fatalf("ProcessReader() = %v", err)
	}
	defer result.Source.(io.Closer).Close()
	got, err := io.ReadAll(result.Source)
	if err != nil || !bytes.Equal(got, archive) {
		t.Fatalf("processed payload changed: got %d bytes, err %v", len(got), err)
	}
	if _, err := NewFilter(&FilterOpts{PackageType: "app", AutoSelect: "kensaku.tar.gz:kensaku.app/Contents/MacOS/kensaku"}).ProcessReader("kensaku.tar.gz", int64(len(archive)), bytes.NewReader(archive), ""); err == nil || !strings.Contains(err.Error(), "cannot be installed as a selected archive member") {
		t.Fatalf("selected app member processing error = %v, want whole-bundle rejection", err)
	}
}

func TestInventoryAppBundleIgnoresSiblingsButNotExecutablesOrOtherBundles(t *testing.T) {
	tests := []struct {
		name    string
		entries []artifactInventoryEntry
		want    string
	}{
		{"Tart layout", []artifactInventoryEntry{
			{identity: "LICENSE"},
			{identity: "__MACOSX/._tart.app"},
			{identity: "tart.app/Contents/MacOS/tart"},
			{identity: "tart.app/Contents/Info.plist"},
		}, "tart.app"},
		{"standalone CLI sibling", []artifactInventoryEntry{
			{identity: "tart.app/Contents/MacOS/tart"},
			{identity: "tart-cli", stagedPath: "tart-cli", targetCompatible: true, runnable: true},
		}, ""},
		{"two bundles", []artifactInventoryEntry{
			{identity: "One.app/Contents/MacOS/one"},
			{identity: "Two.app/Contents/MacOS/two"},
		}, ""},
		{"nested bundle", []artifactInventoryEntry{{identity: "dist/tart.app/Contents/MacOS/tart"}}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inventory := &artifactInventory{}
			for i := range tt.entries {
				entry := tt.entries[i]
				inventory.entries = append(inventory.entries, &entry)
			}
			got, ok := inventoryAppBundle(inventory)
			if wantOK := tt.want != ""; ok != wantOK || got != tt.want {
				t.Fatalf("inventoryAppBundle() = %q, %t; want %q", got, ok, tt.want)
			}
		})
	}
}

func TestProcessReaderResolvesGenericAppAndMixedBinaryArchives(t *testing.T) {
	useHost(t, testDarwinARM)
	usePackageManagers(t, "app")
	tests := []struct {
		name    string
		members []bundleMember
		want    Kind
		payload string
	}{
		{"app only", append([]bundleMember{{name: "LICENSE", body: "license"}}, kensakuBundle...), KindAppBundle, "kensaku.tar.gz"},
		{"standalone sibling", append(append([]bundleMember(nil), kensakuBundle...), bundleMember{name: "kensaku-cli", body: "#!/bin/sh\n", mode: 0o755}), KindBinary, "kensaku-cli"},
		{"binary only", []bundleMember{{name: "kensaku", body: "#!/bin/sh\n", mode: 0o755}}, KindBinary, "kensaku"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			archive := gzipBytes(t, tarMembers(t, tt.members...))
			result, err := NewFilter(&FilterOpts{NonInteractive: true}).ProcessReader("kensaku.tar.gz", int64(len(archive)), bytes.NewReader(archive), "")
			if err != nil {
				t.Fatal(err)
			}
			defer result.Source.(io.Closer).Close()
			if result.Kind != tt.want || result.Name != tt.payload {
				t.Fatalf("ProcessReader() = kind %q name %q; want kind %q name %q", result.Kind, result.Name, tt.want, tt.payload)
			}
		})
	}
}

func TestProcessReaderRejectsGenericAppWithoutDarwinAppManager(t *testing.T) {
	useHost(t, testLinuxAMD)
	usePackageManagers(t)
	archive := gzipBytes(t, tarMembers(t, kensakuBundle...))
	if _, err := NewFilter(&FilterOpts{NonInteractive: true}).ProcessReader("kensaku.tar.gz", int64(len(archive)), bytes.NewReader(archive), ""); err == nil || !strings.Contains(err.Error(), "no compatible") {
		t.Fatalf("ProcessReader() = %v, want app archive rejected on Linux", err)
	}
}

func tarMembers(t *testing.T, members ...bundleMember) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, m := range members {
		typeflag := m.typeflag
		if typeflag == 0 {
			typeflag = tar.TypeReg
			if strings.HasSuffix(m.name, "/") {
				typeflag = tar.TypeDir
			}
		}
		mode := m.mode
		if mode == 0 {
			mode = 0o644
		}
		header := &tar.Header{Name: m.name, Mode: mode, Typeflag: typeflag, Linkname: m.link}
		if typeflag == tar.TypeReg {
			header.Size = int64(len(m.body))
		}
		if err := tw.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(m.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func gzipBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func writeArchive(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

var kensakuBundle = []bundleMember{
	{name: "kensaku.app/", mode: 0o755},
	{name: "kensaku.app/Contents/Info.plist", body: "<plist/>"},
	{name: "kensaku.app/Contents/MacOS/kensaku", body: "#!/bin/sh\n", mode: 0o755},
	{name: "kensaku.app/Contents/Frameworks/Lib.framework/Versions/A/Lib", body: "lib", mode: 0o755},
	{name: "kensaku.app/Contents/Frameworks/Lib.framework/Lib", typeflag: tar.TypeSymlink, link: "Versions/A/Lib"},
}

func TestExtractAppBundleFromTarGz(t *testing.T) {
	members := append([]bundleMember{{name: "README.txt", body: "ignored"}}, kensakuBundle...)
	archive := writeArchive(t, "kensaku.app.tar.gz", gzipBytes(t, tarMembers(t, members...)))
	dest := t.TempDir()

	bundle, err := ExtractAppBundle(archive, dest)
	if err != nil {
		t.Fatal(err)
	}
	if bundle != "kensaku.app" {
		t.Fatalf("bundle = %q, want kensaku.app", bundle)
	}
	executable := filepath.Join(dest, "kensaku.app", "Contents", "MacOS", "kensaku")
	// Windows has no executable bits to check.
	wantExec := runtime.GOOS != "windows"
	info, err := os.Stat(executable)
	if err != nil || wantExec && info.Mode()&0o111 == 0 {
		t.Fatalf("executable = %v, %v; want an executable file", info, err)
	}
	if info, err := os.Stat(filepath.Join(dest, "kensaku.app", "Contents", "Info.plist")); err != nil || wantExec && info.Mode()&0o111 != 0 {
		t.Fatalf("Info.plist = %v, %v; want a non-executable file", info, err)
	}
	if target, err := os.Readlink(filepath.Join(dest, "kensaku.app", "Contents", "Frameworks", "Lib.framework", "Lib")); err != nil || filepath.ToSlash(target) != "Versions/A/Lib" {
		t.Fatalf("framework symlink = %q, %v", target, err)
	}
	if _, err := os.Stat(filepath.Join(dest, "README.txt")); !os.IsNotExist(err) {
		t.Fatalf("a member outside the bundle was extracted: %v", err)
	}
}

func TestExtractAppBundleFromZip(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range map[string]string{"Tool.app/Contents/MacOS/Tool": "bin", "__MACOSX/._Tool.app": "junk"} {
		header := &zip.FileHeader{Name: name, Method: zip.Deflate}
		header.SetMode(0o755)
		w, err := zw.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()

	bundle, err := ExtractAppBundle(writeArchive(t, "Tool.app.zip", buf.Bytes()), dest)
	if err != nil || bundle != "Tool.app" {
		t.Fatalf("ExtractAppBundle() = %q, %v; want Tool.app", bundle, err)
	}
	if _, err := os.Stat(filepath.Join(dest, "Tool.app", "Contents", "MacOS", "Tool")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, "__MACOSX")); !os.IsNotExist(err) {
		t.Fatalf("__MACOSX was extracted: %v", err)
	}
}

func TestExtractAppBundleRejectsUnsafeOrWrongArchives(t *testing.T) {
	tests := []struct {
		name    string
		members []bundleMember
		want    string
	}{
		{"parent traversal", []bundleMember{{name: "../evil.app/Contents/x", body: "x"}}, "invalid archive member"},
		{"traversal inside the bundle", []bundleMember{{name: "Tool.app/../../evil", body: "x"}}, "invalid archive member"},
		{"traversal in a skipped member", append([]bundleMember{{name: "docs/../../evil", body: "x"}}, kensakuBundle...), "invalid archive member"},
		{"absolute path", []bundleMember{{name: "/tmp/Tool.app/Contents/x", body: "x"}}, "invalid archive member"},
		{"multiple app bundles", []bundleMember{{name: "A.app/Contents/x", body: "x"}, {name: "B.app/Contents/x", body: "x"}}, "more than one app bundle"},
		{"no app bundle", []bundleMember{{name: "tool", body: "x", mode: 0o755}, {name: "docs/readme", body: "x"}}, "does not contain a top-level .app bundle"},
		{"app bundle that is not top level", []bundleMember{{name: "dist/Tool.app/Contents/x", body: "x"}}, "does not contain a top-level .app bundle"},
		{"absolute symlink", []bundleMember{{name: "Tool.app/link", typeflag: tar.TypeSymlink, link: "/etc/passwd"}}, "not a relative path"},
		{"symlink leaving the bundle", []bundleMember{{name: "Tool.app/Contents/link", typeflag: tar.TypeSymlink, link: "../../../outside"}}, "leaves the app bundle"},
		{"symlink to a sibling of the bundle", []bundleMember{{name: "Tool.app/link", typeflag: tar.TypeSymlink, link: "../Other.app"}}, "leaves the app bundle"},
		{"member written through a symlink", []bundleMember{
			{name: "Tool.app/link", typeflag: tar.TypeSymlink, link: "."},
			{name: "Tool.app/link/file", body: "x"},
		}, "crosses a file or symbolic link"},
		{"hard link", []bundleMember{{name: "Tool.app/a", body: "x"}, {name: "Tool.app/b", typeflag: tar.TypeLink, link: "Tool.app/a"}}, "hard link"},
		{"duplicate member", []bundleMember{{name: "Tool.app/a", body: "x"}, {name: "Tool.app/a", body: "y"}}, "duplicate"},
		{"special file", []bundleMember{{name: "Tool.app/fifo", typeflag: tar.TypeFifo}}, "not a file, directory or symbolic link"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			archive := writeArchive(t, "Tool.app.tar.gz", gzipBytes(t, tarMembers(t, tt.members...)))
			dest := t.TempDir()
			bundle, err := ExtractAppBundle(archive, dest)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("ExtractAppBundle() = %q, %v; want error containing %q", bundle, err, tt.want)
			}
			if _, statErr := os.Lstat(filepath.Join(filepath.Dir(dest), "evil")); statErr == nil {
				t.Fatal("a member escaped the destination")
			}
		})
	}
}

func TestExtractAppBundleRejectsNonArchives(t *testing.T) {
	for name, data := range map[string][]byte{
		"plain file":           []byte("#!/bin/sh\n"),
		"gzip of a plain file": gzipBytes(t, []byte("not a tar archive")),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ExtractAppBundle(writeArchive(t, "Tool.app.tar.gz", data), t.TempDir()); err == nil {
				t.Fatal("ExtractAppBundle() succeeded, want an error")
			}
		})
	}
}
