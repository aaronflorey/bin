package assets

// The selection evaluation measures the resolver against real releases that the
// pinned compatibility corpus does not hold. An independent scorer picks an
// asset per release and target; the test fails when the resolver refuses too
// many of the releases the scorer can resolve. Picking a different asset is
// only reported, for review. Run it on a fresh sample with
// `mise run selection-eval`, or on an existing one with:
//
//	BIN_SELECTION_SAMPLE=/abs/sample.json go test ./pkg/assets -run '^TestSelectionEval$' -count=1 -v
//
// BIN_SELECTION_MIN_RESOLVED sets the required percentage (default 90).

import (
	"cmp"
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type sampledRelease struct {
	Repo   string   `json:"repo"`
	Tag    string   `json:"tag"`
	Assets []string `json:"assets"`
}

func TestSelectionEval(t *testing.T) {
	path := os.Getenv("BIN_SELECTION_SAMPLE")
	if path == "" {
		t.Skip("BIN_SELECTION_SAMPLE not set")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var releases []sampledRelease
	if err := json.Unmarshal(data, &releases); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	minResolved, err := strconv.ParseFloat(cmp.Or(os.Getenv("BIN_SELECTION_MIN_RESOLVED"), "90"), 64)
	if err != nil {
		t.Fatalf("BIN_SELECTION_MIN_RESOLVED: %v", err)
	}

	targets := []struct {
		platform hostPlatform
		managers []string
	}{
		{testLinuxAMD, []string{"deb"}},
		{hostPlatform{OS: "linux", Arch: "arm64", Libc: "glibc"}, []string{"deb"}},
		{testDarwinARM, []string{"dmg", "app"}},
		{testWindowsAMD, nil},
	}
	for _, target := range targets {
		name := target.platform.OS + "/" + target.platform.Arch
		t.Run(name, func(t *testing.T) {
			useHost(t, target.platform)
			usePackageManagers(t, target.managers...)

			var agree, differs, refused int
			for _, release := range releases {
				product := release.Repo[strings.LastIndex(release.Repo, "/")+1:]
				reference := referencePick(release.Assets, product, target.platform)
				if reference == "" {
					continue
				}
				candidates := make([]*Asset, 0, len(release.Assets))
				for _, asset := range release.Assets {
					candidates = append(candidates, &Asset{Name: asset})
				}
				selected, err := NewFilter(&FilterOpts{NonInteractive: true}).FilterAssets(product, candidates)
				switch {
				case err != nil:
					refused++
					t.Logf("refused %s@%s %s: error %q, reference %s", release.Repo, release.Tag, name, err, reference)
				case selected.Name != reference:
					differs++
					t.Logf("differs %s@%s %s: resolver %s, reference %s", release.Repo, release.Tag, name, selected.Name, reference)
				default:
					agree++
				}
			}

			counted := agree + differs + refused
			if counted == 0 {
				t.Fatal("the sample holds no release the reference can resolve")
			}
			resolved := 100 * float64(agree+differs) / float64(counted)
			t.Logf("summary %s: counted %d, agree %d, differs %d, refused %d, resolved %.1f%%", name, counted, agree, differs, refused, resolved)
			if resolved < minResolved {
				t.Errorf("resolved %.1f%% of %d releases, want at least %g%%", resolved, counted, minResolved)
			}
		})
	}
}

// The reference picker shares no code with the resolver, so that it stays an
// outside opinion. It scores each asset name and takes the best.

var (
	refToken     = regexp.MustCompile(`[a-z0-9]+`)
	refByproduct = regexp.MustCompile(`(checksum|sha\d+sum|\.sha\d*$|\.sha\d+\.txt$|\.md5$|\.sig$|\.asc$|\.pem$|\.crt$|\.pub$|\.minisig$|\.json$|\.jsonl$|\.txt$|\.md$|\.ya?ml$|\.sbom|\.spdx|\.cdx|\.intoto|\.bundle$|\.sigstore|provenance|attestation|\.cert$|\.toml$|\.sh$|\.ps1$|\.rb$|\.py$|\.html$|\.pdf$|\.png$|\.svg$|\.1$|\.blockmap$|\.sarif$|\.csv$|\.zsync$|\.d\.ts$|\.js$|\.wasm$|\.jar$)`)
	refForeign   = regexp.MustCompile(`\.(deb|rpm|apk|msi|msix|pkg|dmg|appimage|snap|flatpak|flatpakref|whl|vsix|nupkg|gem|crate|aab|ipa|exe|dll|so|dylib|a|lib|pdb)$`)
	refArchive   = regexp.MustCompile(`\.(tar\.gz|tgz|tar\.xz|txz|tar\.bz2|tbz2?|tar\.zst|zip|gz|xz|bz2|zst|tar|7z)$`)
)

var refOS = map[string]string{
	"linux": "linux", "darwin": "darwin", "macos": "darwin", "mac": "darwin", "osx": "darwin", "apple": "darwin", "macosx": "darwin",
	"windows": "windows", "win": "windows", "win32": "windows", "win64": "windows", "freebsd": "freebsd", "openbsd": "openbsd",
	"netbsd": "netbsd", "android": "android", "illumos": "illumos", "solaris": "solaris", "ios": "ios", "wasi": "wasi", "wasm": "wasm", "wasm32": "wasm",
}

var refArch = map[string]string{
	"amd64": "amd64", "x86_64": "amd64", "x64": "amd64", "x8664": "amd64", "64bit": "amd64",
	"arm64": "arm64", "aarch64": "arm64",
	"386": "386", "i386": "386", "i686": "386", "x86": "386", "32bit": "386", "i586": "386",
	"arm": "arm", "armv7": "arm", "armv6": "arm", "armhf": "arm", "armv7l": "arm", "armv6l": "arm", "armv5": "arm", "armel": "arm",
	"riscv64": "riscv64", "ppc64le": "ppc64le", "ppc64": "ppc64", "s390x": "s390x", "mips": "mips", "mipsle": "mips", "mips64": "mips64", "mips64le": "mips64", "loong64": "loong64", "loongarch64": "loong64",
	"universal": "universal", "universal2": "universal", "all": "universal",
}

// referencePick returns the best-scoring asset for platform, or "" when none
// could run there.
func referencePick(names []string, product string, platform hostPlatform) string {
	best, bestScore := "", 0
	for _, name := range names {
		score, ok := referenceScore(strings.ToLower(name), strings.ToLower(product), platform)
		if !ok {
			continue
		}
		// Ties go to the shorter name, then the lexically smaller one.
		if best == "" || cmp.Or(cmp.Compare(bestScore, score), cmp.Compare(len(name), len(best)), cmp.Compare(name, best)) < 0 {
			best, bestScore = name, score
		}
	}
	return best
}

func referenceScore(name, product string, platform hostPlatform) (int, bool) {
	windowsExecutable := platform.OS == "windows" && strings.HasSuffix(name, ".exe")
	if refByproduct.MatchString(name) || (refForeign.MatchString(name) && !windowsExecutable) {
		return 0, false
	}
	score := 0
	normalized := strings.NewReplacer("x86_64", "x8664", "x86-64", "x8664").Replace(name)
	for _, token := range refToken.FindAllString(normalized, -1) {
		if system, ok := refOS[token]; ok {
			if system != platform.OS {
				return 0, false
			}
			score += 100
		}
		if arch, ok := refArch[token]; ok {
			switch {
			case arch == platform.Arch:
				score += 50
			case arch == "universal" && platform.OS == "darwin":
				score += 40
			case arch == "amd64" && platform.OS == "darwin" && platform.Arch == "arm64":
				score += 5
			default:
				return 0, false
			}
		}
		switch {
		case token == "musl":
			score -= 5
		case token == "gnu" || token == "glibc":
			score += 5
		case token == "static":
			score -= 2
		case slices.Contains([]string{"debug", "dbg", "symbols", "dsym", "src", "source", "sources", "docs", "doc", "vendor", "completions", "man"}, token):
			score -= 60
		}
	}
	if refArchive.MatchString(name) {
		score += 10
	}
	if strings.Contains(name, product) {
		score += 20
	}
	return score, true
}
