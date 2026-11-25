package assets

import (
	"github.com/aaronflorey/bin/pkg/systempackage"
)

// Kind says how a release asset is installed. Every asset of a release is
// classified into one kind, and the kinds compete in one ranking.
type Kind string

const (
	// KindBinary is a standalone executable or an archive holding one. It is
	// the zero value's meaning too: a file that names no kind is a binary.
	KindBinary Kind = "binary"
	// KindSystemPackage is a package a package manager or disk image installs
	// (deb, rpm, apk, flatpak, dmg).
	KindSystemPackage Kind = "system package"
	// KindAppBundle is an archive holding a macOS ".app" bundle.
	KindAppBundle Kind = "app bundle"
)

// SystemPackageKinds are the kinds installed through the system-package
// lifecycle rather than as a binary.
var SystemPackageKinds = []Kind{KindSystemPackage, KindAppBundle}

// classifyAsset reports an asset's kind and, for the non-binary kinds, its
// package type. installable is false for package files bin cannot install at
// all (".msi", ".whl", pacman packages), which are never candidates.
func classifyAsset(name string) (kind Kind, packageType string, installable bool) {
	if packageType, ok := systempackage.DetectType(name); ok {
		if packageType == systempackage.TypeApp {
			return KindAppBundle, packageType, true
		}
		return KindSystemPackage, packageType, true
	}
	return KindBinary, "", !looksLikePackageArtifact(name)
}

// KindOf returns the kind an asset name installs as.
func KindOf(name string) Kind {
	kind, _, _ := classifyAsset(name)
	return kind
}

// Label names an asset for a prompt, adding its kind when it is not a binary:
// "tool_1.0_universal.dmg (system package: dmg)".
func Label(name string) string {
	switch kind, packageType, _ := classifyAsset(name); kind {
	case KindSystemPackage:
		return name + " (" + string(kind) + ": " + packageType + ")"
	case KindAppBundle:
		return name + " (" + string(kind) + ")"
	default:
		return name
	}
}

// kindRanking orders the kinds best first. By default a binary wins and a
// system package is preferred over an app bundle; --prefer-system-package
// moves binaries last.
func kindRanking(preferSystemPackage bool) []Kind {
	if preferSystemPackage {
		return []Kind{KindSystemPackage, KindAppBundle, KindBinary}
	}
	return []Kind{KindBinary, KindSystemPackage, KindAppBundle}
}
