package assets

import (
	"archive/tar"
	"bytes"
	"debug/pe"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aaronflorey/bin/pkg/digest"
	"github.com/aaronflorey/bin/pkg/systempackage"
	"github.com/ulikunitz/xz"
)

type compatibilityManifest struct {
	Cases []compatibilityCase `json:"cases"`
}

type compatibilityCase struct {
	Repo     string   `json:"repo"`
	Tag      string   `json:"tag"`
	Batch    string   `json:"batch"`
	Target   string   `json:"target"`
	Assets   []string `json:"assets"`
	Explicit []struct {
		Asset       string `json:"asset"`
		PackageType string `json:"package_type"`
	} `json:"explicit_selections"`
	Expectation struct {
		Outcome        string   `json:"outcome"`
		Asset          string   `json:"asset"`
		Executables    []string `json:"executables"`
		MainMember     string   `json:"main_member"`
		InstalledName  string   `json:"installed_name"`
		DefaultOutcome string   `json:"default_outcome"`
		DefaultAsset   string   `json:"default_asset"`
		InstallMode    string   `json:"install_mode"`
	} `json:"expectation"`
}

func TestCompatibilityCorpus(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "compatibility", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest compatibilityManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	if len(manifest.Cases) != 50 {
		t.Fatalf("pinned repository count = %d, want 50", len(manifest.Cases))
	}
	counts := map[string]int{}
	for _, tc := range manifest.Cases {
		counts[tc.Batch]++
	}
	if counts["known"] != 20 || counts["independent"] != 15 || counts["held_back"] != 15 {
		t.Fatalf("batch counts = %v, want 20 known, 15 independent, 15 held back", counts)
	}

	for _, tc := range manifest.Cases {
		t.Run(tc.Repo+"/"+tc.Target, func(t *testing.T) {
			parts := strings.Split(tc.Target, "/")
			if len(parts) < 2 || len(parts) > 3 {
				t.Fatalf("invalid target %q", tc.Target)
			}
			platform := hostPlatform{OS: parts[0], Arch: parts[1]}
			if len(parts) == 3 {
				platform.Libc = parts[2]
			}
			useHost(t, platform)
			usePackageManagers(t, "app", "deb", "dmg", "flatpak", "rpm")

			releaseAssets := make([]*Asset, 0, len(tc.Assets))
			for _, name := range tc.Assets {
				releaseAssets = append(releaseAssets, &Asset{Name: name})
			}
			product := tc.Repo[strings.LastIndex(tc.Repo, "/")+1:]
			defaultFilter := NewFilter(&FilterOpts{NonInteractive: true})
			selected, err := defaultFilter.FilterAssets(product, releaseAssets)
			if tc.Expectation.Outcome == "unsupported" {
				if !errors.Is(err, ErrNoCompatibleFiles) || selected != nil {
					t.Fatalf("unsupported target selected %v, error %v", selected, err)
				}
				return
			}
			if tc.Expectation.DefaultOutcome == "ambiguous" {
				if err == nil || !strings.Contains(strings.ToLower(err.Error()), "multiple") {
					t.Fatalf("default result = %#v, %v; want explicit ambiguity refusal", selected, err)
				}
			} else if err != nil || selected == nil || selected.Name != tc.Expectation.DefaultAsset {
				t.Fatalf("default selection = %#v, %v; want %q (release %s)", selected, err, tc.Expectation.DefaultAsset, tc.Tag)
			}

			chosenName := tc.Expectation.DefaultAsset
			f := defaultFilter
			if tc.Expectation.DefaultOutcome == "ambiguous" {
				chosenName = tc.Expectation.Asset
				f = NewFilter(&FilterOpts{NonInteractive: true, AutoSelect: chosenName})
				selected, err = f.FilterAssets(product, releaseAssets)
				if err != nil || selected == nil || selected.Name != chosenName {
					t.Fatalf("explicit selection %q = %#v, %v", chosenName, selected, err)
				}
			}
			if tc.Expectation.Outcome != "supported" || chosenName == "" {
				t.Fatalf("missing reviewed selection for %s %s", tc.Repo, tc.Tag)
			}
			payload := compatibilityPayload(t, chosenName, tc.Expectation.Executables, platform.OS)
			processed, err := f.ProcessReader(chosenName, int64(len(payload)), bytes.NewReader(payload), digest.Bytes(payload))
			if err != nil {
				t.Fatalf("process %s: %v", chosenName, err)
			}
			defer processed.Source.(io.Closer).Close()

			wantKind := KindBinary
			if tc.Expectation.InstallMode == "app" {
				wantKind = KindAppBundle
			} else if KindOf(chosenName) == KindSystemPackage {
				wantKind = KindSystemPackage
			}
			if processed.Kind != wantKind {
				t.Fatalf("processed kind = %q, want %q for %s", processed.Kind, wantKind, chosenName)
			}
			if tc.Expectation.MainMember != "" && wantKind == KindBinary && processed.PackagePath != tc.Expectation.MainMember {
				t.Fatalf("resolved archive member = %q, want %q", processed.PackagePath, tc.Expectation.MainMember)
			}
			if wantKind == KindAppBundle {
				if processed.Name != chosenName || !processed.UnchangedBytes {
					t.Fatalf("app result = name %q unchanged %t; want original asset identity and unchanged bytes", processed.Name, processed.UnchangedBytes)
				}
				archiveBytes, err := io.ReadAll(processed.Source)
				if err != nil {
					t.Fatal(err)
				}
				archivePath := writeArchive(t, filepath.Base(chosenName), archiveBytes)
				bundleName, err := ExtractAppBundle(archivePath, t.TempDir())
				if err != nil || !strings.EqualFold(systempackage.TrimAppSuffix(bundleName), tc.Expectation.InstalledName) {
					t.Fatalf("installed app name = %q, %v; want %q", bundleName, err, tc.Expectation.InstalledName)
				}
			} else {
				gotName := SanitizeName(processed.Name, tc.Tag)
				if tc.Expectation.InstalledName != "" && !strings.EqualFold(gotName, tc.Expectation.InstalledName) {
					t.Fatalf("installed name = %q, want %q", gotName, tc.Expectation.InstalledName)
				}
			}

			for _, explicit := range tc.Explicit {
				opts := &FilterOpts{NonInteractive: true, PackageType: explicit.PackageType}
				if explicit.PackageType != "" {
					opts.Kinds = SystemPackageKinds
					opts.PreferSystemPackage = true
				}
				assisted := NewFilter(opts)
				chosen, err := assisted.FilterAssets(product, releaseAssets)
				if err != nil || chosen == nil || chosen.Name != explicit.Asset {
					t.Fatalf("assisted selection %q (package type %q) = %#v, %v", explicit.Asset, explicit.PackageType, chosen, err)
				}
				body := compatibilityPayload(t, chosen.Name, nil, platform.OS)
				result, err := assisted.ProcessReader(chosen.Name, int64(len(body)), bytes.NewReader(body), digest.Bytes(body))
				if err != nil {
					t.Fatalf("process assisted asset %s: %v", chosen.Name, err)
				}
				if explicit.PackageType != "" && result.Kind != KindSystemPackage {
					t.Fatalf("assisted package result kind = %q, want system package", result.Kind)
				}
				if closer, ok := result.Source.(io.Closer); ok {
					_ = closer.Close()
				}
			}
		})
	}
}

func compatibilityPayload(t *testing.T, asset string, executables []string, targetOS string) []byte {
	t.Helper()
	executable := []byte("#!/bin/sh\nexit 0\n")
	if targetOS == "windows" && strings.HasSuffix(strings.ToLower(asset), ".exe") {
		executable = compatibilityPEFixture(t)
	}
	files := make(map[string]string, len(executables))
	for _, name := range executables {
		files[name] = string(executable)
		if bundle, ok := strings.CutSuffix(name, "/Contents/MacOS/"+filepath.Base(name)); ok {
			files[bundle+"/Contents/Info.plist"] = "<plist/>"
		}
	}
	if len(files) == 0 {
		files[filepath.Base(asset)] = string(executable)
	}
	switch {
	case strings.HasSuffix(asset, ".zip"):
		return buildTestZipArchive(t, files)
	case strings.HasSuffix(asset, ".tar.gz"):
		return buildTestTarGzArchive(t, files)
	case strings.HasSuffix(asset, ".tar.xz"):
		var raw bytes.Buffer
		tw := tar.NewWriter(&raw)
		for name, contents := range files {
			if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(contents))}); err != nil {
				t.Fatal(err)
			}
			if _, err := tw.Write([]byte(contents)); err != nil {
				t.Fatal(err)
			}
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		var compressed bytes.Buffer
		xw, err := xz.NewWriter(&compressed)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := xw.Write(raw.Bytes()); err != nil {
			t.Fatal(err)
		}
		if err := xw.Close(); err != nil {
			t.Fatal(err)
		}
		return compressed.Bytes()
	case strings.HasSuffix(asset, ".bz2"):
		return compatibilityBzip2Script(t)
	default:
		return executable
	}
}

func compatibilityPEFixture(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	b.WriteString("MZ")
	b.Write(make([]byte, 58))
	if err := binary.Write(&b, binary.LittleEndian, uint32(64)); err != nil {
		t.Fatal(err)
	}
	b.WriteString("PE\x00\x00")
	h := pe.FileHeader{Machine: pe.IMAGE_FILE_MACHINE_AMD64, SizeOfOptionalHeader: uint16(binary.Size(pe.OptionalHeader64{})), Characteristics: pe.IMAGE_FILE_EXECUTABLE_IMAGE}
	if err := binary.Write(&b, binary.LittleEndian, h); err != nil {
		t.Fatal(err)
	}
	opt := pe.OptionalHeader64{Magic: 0x20b, NumberOfRvaAndSizes: 16}
	if err := binary.Write(&b, binary.LittleEndian, opt); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
