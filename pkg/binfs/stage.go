package binfs

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/aaronflorey/bin/pkg/digest"
)

// ErrDestinationExists reports that publishing would replace a file without
// permission to.
var ErrDestinationExists = errors.New("destination already exists")

// Staged is a fully written candidate file beside its future destination.
type Staged struct {
	Path string
	// Hash is the hex SHA-256 of the staged content.
	Hash string
	fs   *FS
}

// Stage writes src to a new file next to destination, creating the directory
// if needed. finalize runs on the completed file before it is accepted, to
// validate and set permissions; any failure removes the file.
func (fs *FS) Stage(destination string, src io.Reader, finalize func(stagePath string) error) (staged *Staged, err error) {
	if err := fs.mkdir(filepath.Dir(destination)); err != nil {
		return nil, err
	}
	stagePath, err := fs.temp(destination + ".tmp")
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = fs.Remove(stagePath)
		}
	}()

	file, err := os.OpenFile(stagePath, os.O_WRONLY, 0)
	if err != nil {
		return nil, err
	}
	hash, copyErr := digest.Reader(io.TeeReader(src, file))
	if err := errors.Join(copyErr, file.Close()); err != nil {
		return nil, err
	}
	if err := finalize(stagePath); err != nil {
		return nil, err
	}
	return &Staged{Path: stagePath, Hash: hash, fs: fs}, nil
}

// Discard removes the staged file if it is still there. It is best-effort
// cleanup, so a failure is ignored.
func (s *Staged) Discard() {
	if s != nil && s.Path != "" {
		_ = s.fs.Remove(s.Path)
	}
}

// Publication moves a Staged file to its destination and can undo the move.
// It keeps the previous destination as a backup so Rollback restores it.
type Publication struct {
	staged      *Staged
	destination string
	overwrite   bool
	backup      string
	backedUp    bool
	published   bool
}

// NewPublication prepares publishing staged at destination. Without overwrite
// an existing destination makes Publish fail.
func NewPublication(staged *Staged, destination string, overwrite bool) *Publication {
	return &Publication{staged: staged, destination: destination, overwrite: overwrite}
}

// ReserveBackup picks the path that will hold the previous destination and
// returns it, so a transaction journal can record it before anything moves.
func (p *Publication) ReserveBackup() (string, error) {
	backup, err := p.staged.fs.temp(p.destination + ".rollback")
	if err != nil {
		return "", err
	}
	p.backup = backup
	if err := p.staged.fs.Remove(backup); err != nil {
		return "", err
	}
	return p.backup, nil
}

// Publish backs up any existing destination and moves the staged file into
// place, restoring the backup if the move fails.
func (p *Publication) Publish() error {
	if err := rejectDestinationSymlink(p.destination); err != nil {
		return err
	}
	if err := p.backupDestination(); err != nil {
		return err
	}
	if err := p.staged.fs.Publish(p.staged.Path, p.destination); err != nil {
		return errors.Join(err, p.restoreBackup())
	}
	p.published = true
	return nil
}

func (p *Publication) backupDestination() error {
	info, err := os.Lstat(p.destination)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.IsDir() {
		return fmt.Errorf("refusing to replace directory destination %s", p.destination)
	}
	if !p.overwrite {
		return fmt.Errorf("%s: %w", p.destination, ErrDestinationExists)
	}
	if p.backup == "" {
		return errors.New("rollback artifact was not reserved")
	}
	if err := p.staged.fs.rename(p.destination, p.backup); err != nil {
		return err
	}
	p.backedUp = true
	return nil
}

// Rollback undoes Publish, putting the previous destination back.
func (p *Publication) Rollback() error {
	if !p.published {
		if !p.backedUp {
			return p.Cleanup()
		}
		return p.restoreBackup()
	}
	if err := p.staged.fs.Remove(p.destination); err != nil {
		return err
	}
	p.published = false
	return p.restoreBackup()
}

func (p *Publication) restoreBackup() error {
	if !p.backedUp {
		return nil
	}
	if err := p.staged.fs.rename(p.backup, p.destination); err != nil {
		return err
	}
	p.backup = ""
	p.backedUp = false
	return nil
}

// Cleanup removes the backup once the publication is final.
func (p *Publication) Cleanup() error {
	if p.backup == "" {
		return nil
	}
	err := p.staged.fs.Remove(p.backup)
	if err == nil || os.IsNotExist(err) {
		p.backup = ""
		return nil
	}
	return err
}
