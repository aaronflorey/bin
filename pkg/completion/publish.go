package completion

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/aaronflorey/bin/pkg/binfs"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/digest"
	"github.com/caarlos0/log"
)

// Seams replaced by tests.
var (
	mutateLockedBinary = config.MutateBinaryLocked
	removeFile         = os.Remove
)

// Destination is where the completion of command for shell is installed:
// beside the config file, in a directory bin owns.
func Destination(configPath, shell, command string) (string, error) {
	filename, err := Filename(shell, command)
	if err != nil {
		return "", err
	}
	return destinationOf(configPath, shell, filename)
}

func destinationOf(configPath, shell, filename string) (string, error) {
	absoluteConfigPath, err := filepath.Abs(configPath)
	if err != nil {
		return "", fmt.Errorf("resolve config path: %w", err)
	}
	return filepath.Join(filepath.Dir(absoluteConfigPath), "completions", shell, filename), nil
}

// publish writes content as the managed completion, but only while the
// executable that authorized it is still the one recorded in config.
func publish(target target, expectedHash, shell, filename string, content []byte) (string, error) {
	if err := ValidateText(content); err != nil {
		return "", err
	}

	published := false
	destination := ""
	err := mutateLockedBinary(target.configPath, func(configPath string, binary *config.Binary, others []*config.Binary) error {
		if err := validateDirectBinary(binary); err != nil {
			return err
		}
		if !digest.Matches(binary.Hash, expectedHash) {
			return errors.New("managed binary changed before completion publication")
		}
		if err := verifyExecutable(target.executable, expectedHash); err != nil {
			return err
		}

		var err error
		destination, err = destinationOf(configPath, shell, filename)
		if err != nil {
			return err
		}
		if err := ensureOwnedDirectories(filepath.Dir(destination)); err != nil {
			return err
		}
		overwrite, err := replaceable(binary, others, shell, destination)
		if err != nil {
			return err
		}

		stagePath, err := writeStage(destination, content)
		if err != nil {
			return err
		}
		defer os.Remove(stagePath)
		if err := binfs.PublishStaged(stagePath, destination, overwrite); err != nil {
			return err
		}
		published = true
		if binary.CompletionOwnership == nil {
			binary.CompletionOwnership = map[string]*config.CompletionOwnershipRecord{}
		}
		binary.CompletionOwnership[shell] = &config.CompletionOwnershipRecord{
			Path:   destination,
			SHA256: digest.Bytes(content),
		}
		return nil
	})
	if err != nil {
		if published {
			return "", fmt.Errorf("completion published at %s but could not persist ownership; remove it manually and retry: %w", destination, err)
		}
		return "", err
	}
	return destination, nil
}

// replaceable reports whether destination may be overwritten: false when it
// does not exist yet, true when it holds exactly what bin last published for
// this binary, and an error for anything else, so a user's file is never lost.
func replaceable(binary *config.Binary, others []*config.Binary, shell, destination string) (bool, error) {
	if claimedByAnother(others, destination) {
		return false, fmt.Errorf("completion destination %s is owned by another managed binary", destination)
	}

	ownership := binary.CompletionOwnership[shell]
	info, err := os.Lstat(destination)
	if os.IsNotExist(err) {
		if ownership != nil && ownership.Path != destination {
			return false, fmt.Errorf("completion ownership for %s does not match destination %s", shell, destination)
		}
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return false, fmt.Errorf("refusing to replace symlink completion destination %s", destination)
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("refusing to replace non-regular completion destination %s", destination)
	}
	if ownership == nil || ownership.Path != destination {
		return false, fmt.Errorf("completion destination %s is not owned by this binary", destination)
	}
	hash, err := digest.File(destination)
	if err != nil {
		return false, fmt.Errorf("hash completion destination %s: %w", destination, err)
	}
	if !digest.Matches(hash, ownership.SHA256) {
		return false, fmt.Errorf("completion destination %s was modified", destination)
	}
	return true, nil
}

func claimedByAnother(others []*config.Binary, destination string) bool {
	for _, binary := range others {
		for _, ownership := range binary.CompletionOwnership {
			if ownership != nil && ownership.Path == destination {
				return true
			}
		}
	}
	return false
}

// Cleanup removes the completion files binary owns, as long as their recorded
// ownership still proves they are safe to delete. It is meant to run while the
// binary's config record is locked for removal, and is best-effort: failures
// are logged so they never block removing the binary.
func Cleanup(configPath string, binary *config.Binary, others []*config.Binary) {
	if binary.IsSystemPackage() {
		return
	}

	command := Command(binary)
	for shell, ownership := range binary.CompletionOwnership {
		if ownership == nil {
			continue
		}
		destination, err := ownedDestination(configPath, shell, command, ownership)
		if err != nil {
			log.Warnf("Leaving completion %s: %v", ownership.Path, err)
			continue
		}
		owned, err := replaceable(binary, others, shell, destination)
		if err != nil {
			log.Warnf("Leaving completion %s: %v", ownership.Path, err)
			continue
		}
		if !owned {
			continue
		}
		if err := removeFile(destination); err != nil && !os.IsNotExist(err) {
			log.Warnf("Leaving completion %s: %v", ownership.Path, err)
		}
	}
}

// ownedDestination ensures cleanup only removes the destination publication
// could have written for this binary and shell, not an arbitrary recorded path.
func ownedDestination(configPath, shell, command string, ownership *config.CompletionOwnershipRecord) (string, error) {
	destination, err := Destination(configPath, shell, command)
	if err != nil {
		return "", err
	}
	if ownership.Path != destination {
		return "", fmt.Errorf("completion ownership path is not the canonical managed destination %s", destination)
	}
	return destination, nil
}

// ensureOwnedDirectories creates the completions directory and its per-shell
// child, refusing to use a symlink or file in their place.
//
// os.Root would stop a symlink that escapes the config directory but follows
// one that stays inside it, such as completions -> real, which is refused here
// so everything published stays under the directory bin owns.
func ensureOwnedDirectories(shellDirectory string) error {
	for _, directory := range []string{filepath.Dir(shellDirectory), shellDirectory} {
		info, err := os.Lstat(directory)
		if os.IsNotExist(err) {
			if err := os.Mkdir(directory, 0o700); err != nil && !os.IsExist(err) {
				return fmt.Errorf("create completion directory %s: %w", directory, err)
			}
			info, err = os.Lstat(directory)
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return fmt.Errorf("refusing non-directory or symlink completion directory %s", directory)
		}
	}
	return nil
}

// writeStage writes content to a temporary file beside destination.
func writeStage(destination string, content []byte) (string, error) {
	path, err := binfs.CreateTempFrom(filepath.Dir(destination), filepath.Base(destination)+".tmp-*", bytes.NewReader(content))
	if err != nil {
		return "", fmt.Errorf("stage completion: %w", err)
	}
	return path, nil
}
