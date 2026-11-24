package assets

import (
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
)

// ErrNotRunnablePayload indicates that a direct-binary payload cannot be
// executed on the current platform.
var ErrNotRunnablePayload = errors.New("not a runnable payload")

// machineIDs are the executable-header identifiers of one canonical
// architecture in each binary format bin can install.
type machineIDs struct {
	elf   elf.Machine
	macho macho.Cpu
	pe    uint16
}

var executableMachines = map[string]machineIDs{
	"amd64": {elf.EM_X86_64, macho.CpuAmd64, pe.IMAGE_FILE_MACHINE_AMD64},
	"386":   {elf.EM_386, macho.Cpu386, pe.IMAGE_FILE_MACHINE_I386},
	"arm64": {elf.EM_AARCH64, macho.CpuArm64, pe.IMAGE_FILE_MACHINE_ARM64},
	"arm":   {elf.EM_ARM, macho.CpuArm, pe.IMAGE_FILE_MACHINE_ARM},
}

// elfHostOSes are the operating systems that run ELF executables.
var elfHostOSes = []string{"linux", "android", "freebsd", "openbsd", "netbsd", "dragonfly"}

// ValidateRunnablePayload verifies final bytes, rather than trusting a file
// extension or mode bit. It is the shared safety gate for installs and cached
// runs.
func ValidateRunnablePayload(path, sourceName string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.IsDir() || isNonExecutableName(sourceName) {
		return fmt.Errorf("%w: %s", ErrNotRunnablePayload, sourceName)
	}
	platform := host()
	machine, knownMachine := executableMachines[platform.Arch]
	if hasShebang(path) {
		if platform.isWindows() {
			return fmt.Errorf("%w: Unix script is incompatible with this platform", ErrNotRunnablePayload)
		}
		return nil
	}
	if isWindowsBatchScript(path, sourceName) {
		if platform.isWindows() {
			return nil
		}
		return fmt.Errorf("%w: Windows batch script is incompatible with this platform", ErrNotRunnablePayload)
	}
	if knownMachine {
		if slices.Contains(elfHostOSes, platform.OS) && isELFExecutable(path, machine.elf) ||
			platform.OS == "darwin" && isMachOExecutable(path, machine.macho) ||
			platform.isWindows() && isPEExecutable(path, machine.pe) {
			return nil
		}
	}
	return fmt.Errorf("%w: %s is not a compatible executable or script", ErrNotRunnablePayload, sourceName)
}

func looksLikeLibrary(name string) bool {
	return hasAnySuffix(strings.ToLower(normalizedAssetBasename(name)), []string{".so", ".dylib", ".dll"})
}

func hasShebang(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()

	header := []byte{0, 0}
	if _, err := f.Read(header); err != nil {
		return false
	}
	return header[0] == '#' && header[1] == '!'
}

func isELFExecutable(path string, machine elf.Machine) bool {
	f, err := elf.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	if f.Machine != machine {
		return false
	}

	switch f.Type {
	case elf.ET_EXEC:
		return true
	case elf.ET_DYN:
		sonames, _ := f.DynString(elf.DT_SONAME)
		// A dynamic object with an entry point and no SONAME is runnable, with
		// or without an interpreter (a static PIE has none).
		return len(sonames) == 0 && f.Entry != 0
	default:
		return false
	}
}

func isMachOExecutable(path string, cpu macho.Cpu) bool {
	f, err := macho.Open(path)
	if err == nil {
		defer f.Close()
		return f.Type == macho.TypeExec && f.Cpu == cpu
	}

	fat, err := macho.OpenFat(path)
	if err != nil {
		return false
	}
	defer fat.Close()
	return slices.ContainsFunc(fat.Arches, func(architecture macho.FatArch) bool {
		return architecture.Type == macho.TypeExec && architecture.Cpu == cpu
	})
}

func isPEExecutable(path string, machine uint16) bool {
	f, err := pe.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	return f.OptionalHeader != nil && f.Characteristics&pe.IMAGE_FILE_DLL == 0 && f.Machine == machine
}

func isWindowsBatchScript(path, name string) bool {
	lower := strings.ToLower(normalizedAssetBasename(name))
	if !hasAnySuffix(lower, []string{".bat", ".cmd"}) {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 256)
	n, _ := f.Read(buf)
	text := strings.TrimSpace(strings.ToLower(string(buf[:n])))
	return text != "" && !strings.HasPrefix(text, "#!")
}
