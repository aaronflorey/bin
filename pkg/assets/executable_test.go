package assets

import (
	"debug/elf"
	"os"
	"runtime"
	"testing"
)

func openFDs(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Skip("/proc/self/fd is unavailable")
	}
	return len(entries)
}

// A file rejected for its machine type must still be closed.
func TestIsELFExecutableClosesRejectedFile(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	f, err := elf.Open(self)
	if err != nil {
		t.Skip("test binary is not ELF")
	}
	machine := f.Machine
	_ = f.Close()
	other := elf.EM_MIPS
	if machine == other {
		other = elf.EM_X86_64
	}

	runtime.GC()
	before := openFDs(t)
	for range 20 {
		if isELFExecutable(self, other) {
			t.Fatal("wrong-machine ELF accepted")
		}
	}
	if after := openFDs(t); after > before+2 {
		t.Fatalf("open file descriptors grew from %d to %d", before, after)
	}
}
