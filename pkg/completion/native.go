package completion

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/aaronflorey/bin/pkg/binfs"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/digest"
)

const (
	generatorTimeout = 5 * time.Second
	pipeWait         = 250 * time.Millisecond
	stderrLimit      = 64 << 10
)

var errOutputTooLarge = errors.New("completion generator output exceeds limit")

// generateFromBinary runs the installed executable to produce a completion.
// The executable must still be the one recorded in config, because running a
// replaced file would execute code bin never installed.
func generateFromBinary(target target, binary *config.Binary, shell, command string, args []string) ([]byte, error) {
	if err := verifyExecutable(target.executable, binary.Hash); err != nil {
		return nil, err
	}
	if args == nil {
		if !binfs.SameCommand(binary.RemoteName, command) {
			return nil, fmt.Errorf("default completion generation is unavailable for renamed command %s", command)
		}
		args = []string{"completion", shell}
	}
	return runGenerator(target.executable, args)
}

// runGenerator runs executable directly with argv, never through a shell, in
// an empty working directory with a minimal environment and bounded output.
func runGenerator(executable string, args []string) ([]byte, error) {
	if elevated() {
		return nil, errors.New("refusing to generate completions while elevated")
	}

	workDir, err := os.MkdirTemp("", "bin-completion-*")
	if err != nil {
		return nil, fmt.Errorf("create completion working directory: %w", err)
	}
	defer os.RemoveAll(workDir)

	ctx, cancel := context.WithTimeout(context.Background(), generatorTimeout)
	defer cancel()

	stdout := newOutputBuffer(MaxBytes, cancel)
	stderr := newOutputBuffer(stderrLimit, cancel)
	command := exec.CommandContext(ctx, executable, args...)
	command.Dir = workDir
	command.Env = generatorEnvironment(workDir)
	// A nil Stdin connects the child to the null device instead of inheriting
	// the caller's terminal or input stream.
	command.Stdin = nil
	command.Stdout = stdout
	command.Stderr = stderr
	command.WaitDelay = pipeWait

	waitErr := command.Run()
	if err := stdout.Err(); err != nil {
		return nil, fmt.Errorf("completion stdout: %w", err)
	}
	if err := stderr.Err(); err != nil {
		return nil, fmt.Errorf("completion stderr: %w", err)
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, fmt.Errorf("completion generator timed out after %s", generatorTimeout)
	}
	if waitErr != nil {
		return nil, fmt.Errorf("completion generator failed: %w", waitErr)
	}
	return stdout.Bytes(), nil
}

// verifyExecutable checks that path is still the regular, executable,
// non-symlink file whose content hashes to wantHash.
func verifyExecutable(path, wantHash string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("lstat managed binary %s: %w", path, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("managed binary %s is a symlink", path)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("managed binary %s is not a regular file", path)
	}
	if !executableFileAllowed(info) {
		return fmt.Errorf("managed binary %s is not executable", path)
	}
	hash, err := digest.File(path)
	if err != nil {
		return fmt.Errorf("hash managed binary %s: %w", path, err)
	}
	if !digest.Matches(hash, wantHash) {
		return fmt.Errorf("managed binary %s has changed", path)
	}
	return nil
}

// outputBuffer collects process output up to limit; exceeding it cancels the
// process and records errOutputTooLarge.
type outputBuffer struct {
	limit  int
	cancel context.CancelFunc

	mu  sync.Mutex
	buf bytes.Buffer
	err error
}

func newOutputBuffer(limit int, cancel context.CancelFunc) *outputBuffer {
	return &outputBuffer{limit: limit, cancel: cancel}
}

func (b *outputBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	remaining := b.limit - b.buf.Len()
	if len(data) <= remaining {
		return b.buf.Write(data)
	}
	if remaining > 0 {
		_, _ = b.buf.Write(data[:remaining])
	}
	if b.err == nil {
		b.err = errOutputTooLarge
		b.cancel()
	}
	return remaining, b.err
}

func (b *outputBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.buf.Bytes()...)
}

func (b *outputBuffer) Err() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.err
}
