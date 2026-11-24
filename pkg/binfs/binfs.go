// Package binfs performs the filesystem operations bin needs on installed
// binaries, escalating through sudo when the destination is not writable.
package binfs

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/aaronflorey/bin/pkg/prompt"
	"github.com/aaronflorey/bin/pkg/spinner"
)

// HelperCommand is the first argument of the sudo re-execution. The caller
// must hand everything after it to RunHelper before loading config or running
// hooks, so a privileged helper never executes user-configured commands.
const HelperCommand = "__bin-filesystem"

// Seams replaced by tests; production always uses the defaults.
var (
	execCommand   = exec.Command
	lookPath      = exec.LookPath
	isInteractive = prompt.IsInteractive
	confirmSudo   = prompt.ConfirmDefaultNo
)

// operation names travel over the sudo argv protocol, so each value is part of
// the contract between a process and its elevated copy.
type operation string

const (
	opMkdir   operation = "mkdir"
	opTemp    operation = "temp"
	opRename  operation = "rename"
	opPublish operation = "publish"
	opRemove  operation = "remove"
)

// FS runs filesystem operations for one binary's transaction. Sudo consent,
// once given, applies to every later operation on the same FS.
type FS struct {
	nonInteractive bool
	sudo           string
	executable     string
}

// New returns an FS that never prompts for sudo when nonInteractive is set.
func New(nonInteractive bool) *FS {
	return &FS{nonInteractive: nonInteractive}
}

func (fs *FS) mkdir(dir string) error {
	_, err := fs.run(opMkdir, dir)
	return err
}

// temp creates an empty file named after pattern in its directory and returns
// its path. The file is owned by the caller even when created through sudo.
func (fs *FS) temp(pattern string) (string, error) {
	return fs.run(opTemp, pattern)
}

func (fs *FS) rename(oldPath, newPath string) error {
	_, err := fs.run(opRename, oldPath, newPath)
	return err
}

// Publish moves a staged file to destination, which must not exist.
func (fs *FS) Publish(stagePath, destination string) error {
	_, err := fs.run(opPublish, stagePath, destination)
	return err
}

func (fs *FS) Remove(path string) error {
	_, err := fs.run(opRemove, path)
	return err
}

func (fs *FS) run(op operation, paths ...string) (string, error) {
	result, err := perform(op, paths)
	if !errors.Is(err, os.ErrPermission) || !sudoRetrySupported || ProcessElevated() {
		return result, err
	}
	if fs.sudo == "" {
		if err := fs.askForSudo(err, paths[len(paths)-1]); err != nil {
			return "", err
		}
	}

	args := []string{"--", fs.executable, HelperCommand, string(op)}
	// Relative paths must refer to the same working directory under sudo.
	for _, path := range paths {
		absolute, pathErr := filepath.Abs(path)
		if pathErr != nil {
			return "", pathErr
		}
		args = append(args, absolute)
	}
	child := execCommand(fs.sudo, args...)
	var output bytes.Buffer
	child.Stdin, child.Stdout, child.Stderr = os.Stdin, &output, os.Stderr
	resume := spinner.Pause()
	defer resume()
	if sudoErr := child.Run(); sudoErr != nil {
		return "", errors.Join(err, fmt.Errorf("sudo filesystem retry failed: %w", sudoErr))
	}
	return strings.TrimSuffix(output.String(), "\n"), nil
}

// askForSudo records consent for the retry. It returns permissionErr, possibly
// joined with the reason asking failed, when sudo cannot be used.
func (fs *FS) askForSudo(permissionErr error, path string) error {
	if fs.nonInteractive || !isInteractive() {
		return permissionErr
	}
	sudo, lookupErr := lookPath("sudo")
	if lookupErr != nil {
		return permissionErr
	}
	executable, executableErr := os.Executable()
	if executableErr != nil {
		return errors.Join(permissionErr, executableErr)
	}
	if confirmErr := confirmSudo(fmt.Sprintf("Permission denied for %s. Use sudo for this binary's filesystem changes?", path)); confirmErr != nil {
		return errors.Join(permissionErr, confirmErr)
	}
	fs.sudo, fs.executable = sudo, executable
	return nil
}

func perform(op operation, paths []string) (string, error) {
	switch {
	case op == opMkdir && len(paths) == 1:
		return "", os.MkdirAll(paths[0], 0o755)
	case op == opTemp && len(paths) == 1:
		file, err := os.CreateTemp(filepath.Dir(paths[0]), filepath.Base(paths[0])+"-*")
		if err != nil {
			return "", err
		}
		if err := file.Close(); err != nil {
			_ = os.Remove(file.Name())
			return "", err
		}
		return file.Name(), nil
	case op == opRename && len(paths) == 2:
		return "", os.Rename(paths[0], paths[1])
	case op == opPublish && len(paths) == 2:
		return "", PublishStaged(paths[0], paths[1], false)
	case op == opRemove && len(paths) == 1:
		return "", os.Remove(paths[0])
	default:
		return "", fmt.Errorf("invalid binary filesystem operation %q", op)
	}
}

// RunHelper executes one operation as the elevated copy of bin. args is the
// argv after HelperCommand.
func RunHelper(args []string) error {
	if !ProcessElevated() {
		return errors.New("binary filesystem helper requires elevated privileges")
	}
	if len(args) < 2 {
		return errors.New("missing binary filesystem operation")
	}
	op := operation(args[0])
	result, err := perform(op, args[1:])
	if err != nil {
		return err
	}
	if op == opTemp {
		// The caller must be able to fill and validate its staging file without sudo.
		if err := returnFileToSudoCaller(result); err != nil {
			_ = os.Remove(result)
			return err
		}
		_, err = fmt.Fprintln(os.Stdout, result)
	}
	return err
}
