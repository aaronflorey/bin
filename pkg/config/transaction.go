package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/aaronflorey/bin/pkg/digest"
)

// UnresolvedBinaryTransaction records a direct-binary commit that has not been
// confirmed: either in flight, journaled before its publication starts, or
// finished without a confirmed rollback. It is keyed by the managed binary path
// in the configuration and owned by ID.
type UnresolvedBinaryTransaction struct {
	ID              string  `json:"id"`
	DestinationPath string  `json:"destination_path"`
	ArtifactPath    string  `json:"artifact_path,omitempty"`
	Previous        *Binary `json:"previous,omitempty"`
	Intended        *Binary `json:"intended"`
}

// BinaryTransaction combines a single managed-record update with the external
// executable publication it represents. Every field is required. Publish and
// Rollback run while the config mutex and cross-process config lock are held,
// so they must be short.
type BinaryTransaction struct {
	ID       string
	Intended *Binary
	// DestinationPath is where Publish installs the executable.
	DestinationPath string
	// ReserveRollbackArtifact returns the backup path Publish may use; it must
	// be a rollback sibling of DestinationPath.
	ReserveRollbackArtifact func() (string, error)
	Publish                 func() error
	Rollback                func() error
	// Cleanup discards the rollback artifact once the commit is saved.
	Cleanup func() error
}

// CommitBinaryTransaction publishes an external executable mutation and its
// one managed record while holding both config locks. It reloads current state
// before publishing and preserves every record other than Intended.Path.
//
// A journal file written before Publish is the durable record that the
// publication may be half done; it is removed only once the commit or its
// rollback is confirmed.
func CommitBinaryTransaction(transaction BinaryTransaction) error {
	if err := validateBinaryTransaction(transaction); err != nil {
		return err
	}
	path := transaction.Intended.Path

	return updateConfig(func(configPath string, loaded *config) error {
		if err := checkBinaryResolved(loaded, path); err != nil {
			return err
		}

		previous := CloneBinary(loaded.Bins[path])
		transaction.Intended = preserveLocalCompletionSettings(previous, transaction.Intended)
		unresolved, err := prepareUnresolvedTransaction(transaction, previous)
		if err != nil {
			return err
		}
		if err := writeTransactionJournal(configPath, path, unresolved); err != nil {
			return fmt.Errorf("persist transaction intent: %w", err)
		}
		if err := transaction.Publish(); err != nil {
			return finishFailedBinaryTransaction(configPath, loaded, transaction, previous, unresolved, err)
		}

		loaded.Bins[path] = CloneBinary(transaction.Intended)
		if err := writeConfig(configPath, *loaded); err != nil {
			return finishFailedBinaryTransaction(configPath, loaded, transaction, previous, unresolved, err)
		}
		loaded.UnresolvedTransactions[path] = unresolved
		if err := transaction.Cleanup(); err != nil {
			return err
		}
		if err := removeOwnedTransactionJournal(configPath, path, transaction.ID); err != nil {
			return err
		}
		delete(loaded.UnresolvedTransactions, path)
		return nil
	})
}

// RecoverBinaryTransaction resolves an incomplete transaction from the current
// managed record and owned filesystem evidence. It only accepts unambiguous
// previous, intended, or never-published states.
func RecoverBinaryTransaction(path string) error {
	if path == "" {
		return errors.New("binary transaction recovery requires path")
	}

	return updateConfig(func(configPath string, loaded *config) error {
		unresolved, ok := loaded.UnresolvedTransactions[path]
		if !ok {
			return fmt.Errorf("%w: %s", errTransactionOwnershipMismatch, path)
		}

		current := loaded.Bins[path]
		if !current.Equal(unresolved.Previous) && !current.Equal(unresolved.Intended) {
			return errors.New("transaction config evidence is ambiguous")
		}
		resolved, err := resolveTransactionEvidence(*unresolved)
		if err != nil {
			return err
		}

		if resolved == nil {
			delete(loaded.Bins, path)
		} else {
			loaded.Bins[path] = resolved
		}
		delete(loaded.UnresolvedTransactions, path)
		if err := writeConfig(configPath, *loaded); err != nil {
			loaded.UnresolvedTransactions[path] = unresolved
			return err
		}
		if err := removeOwnedTransactionJournal(configPath, path, unresolved.ID); err != nil {
			loaded.UnresolvedTransactions[path] = unresolved
			return fmt.Errorf("remove resolved transaction journal: %w", err)
		}
		return nil
	})
}

func resolveTransactionEvidence(unresolved UnresolvedBinaryTransaction) (*Binary, error) {
	if unresolved.Intended == nil || unresolved.DestinationPath == "" {
		return nil, errors.New("transaction recovery has unsafe or incomplete filesystem evidence")
	}
	if unresolved.ArtifactPath != "" && !ownedRollbackArtifact(unresolved.DestinationPath, unresolved.ArtifactPath) {
		return nil, errors.New("transaction recovery has unsafe or incomplete filesystem evidence")
	}
	destinationHash, destinationExists, err := transactionFileHash(unresolved.DestinationPath)
	if err != nil {
		return nil, err
	}
	backupHash, backupExists := "", false
	if unresolved.ArtifactPath != "" {
		backupHash, backupExists, err = transactionFileHash(unresolved.ArtifactPath)
		if err != nil {
			return nil, err
		}
	}
	if unresolved.Previous == nil && !destinationExists && !backupExists {
		return nil, nil
	}
	if destinationExists && digest.Matches(destinationHash, unresolved.Intended.Hash) {
		if backupExists {
			if unresolved.Previous == nil || !digest.Matches(backupHash, unresolved.Previous.Hash) {
				return nil, errors.New("transaction backup does not match previous binary")
			}
			if err := os.Remove(unresolved.ArtifactPath); err != nil {
				return nil, err
			}
		}
		return CloneBinary(unresolved.Intended), nil
	}
	if unresolved.Previous != nil && destinationExists && digest.Matches(destinationHash, unresolved.Previous.Hash) {
		if backupExists {
			if !digest.Matches(backupHash, unresolved.Previous.Hash) {
				return nil, errors.New("transaction backup does not match previous binary")
			}
			if err := os.Remove(unresolved.ArtifactPath); err != nil {
				return nil, err
			}
		}
		return CloneBinary(unresolved.Previous), nil
	}
	if unresolved.Previous != nil && !destinationExists && backupExists && digest.Matches(backupHash, unresolved.Previous.Hash) {
		if err := os.Rename(unresolved.ArtifactPath, unresolved.DestinationPath); err != nil {
			return nil, err
		}
		return CloneBinary(unresolved.Previous), nil
	}
	return nil, errors.New("transaction filesystem evidence is ambiguous")
}

func transactionFileHash(path string) (string, bool, error) {
	hash, err := digest.File(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return hash, true, nil
}

func validateBinaryTransaction(transaction BinaryTransaction) error {
	if transaction.ID == "" || transaction.Intended == nil || transaction.Intended.Path == "" || transaction.DestinationPath == "" ||
		transaction.ReserveRollbackArtifact == nil || transaction.Publish == nil || transaction.Rollback == nil || transaction.Cleanup == nil {
		return errors.New("binary transaction requires owner, intended binary, destination, rollback artifact, publish, rollback, and cleanup")
	}
	if !safeTransactionID(transaction.ID) {
		return fmt.Errorf("invalid binary transaction owner %q", transaction.ID)
	}
	return nil
}

// finishFailedBinaryTransaction rolls back a publication that failed. When the
// rollback is confirmed the journal is dropped; otherwise the transaction stays
// unresolved in memory and config.json, and its journal stays on disk.
func finishFailedBinaryTransaction(configPath string, loaded *config, transaction BinaryTransaction, previous *Binary, unresolved *UnresolvedBinaryTransaction, operationErr error) error {
	path := transaction.Intended.Path
	rollbackErr := transaction.Rollback()
	restoreTransactionRecord(loaded, path, previous)

	if rollbackErr == nil {
		if err := removeOwnedTransactionJournal(configPath, path, transaction.ID); err != nil {
			loaded.UnresolvedTransactions[path] = unresolved
			return errors.Join(operationErr, err)
		}
		return operationErr
	}

	loaded.UnresolvedTransactions[path] = unresolved
	if err := writeConfig(configPath, *loaded); err != nil {
		return errors.Join(operationErr, rollbackErr, fmt.Errorf("persist unresolved transaction: %w", err))
	}
	return errors.Join(operationErr, rollbackErr)
}

func prepareUnresolvedTransaction(transaction BinaryTransaction, previous *Binary) (*UnresolvedBinaryTransaction, error) {
	artifact, err := transaction.ReserveRollbackArtifact()
	if err != nil {
		return nil, fmt.Errorf("reserve rollback artifact: %w", err)
	}
	if !ownedRollbackArtifact(transaction.DestinationPath, artifact) {
		return nil, errors.New("reserved rollback artifact is not owned by transaction destination")
	}
	return &UnresolvedBinaryTransaction{
		ID:              transaction.ID,
		DestinationPath: transaction.DestinationPath,
		ArtifactPath:    artifact,
		Previous:        CloneBinary(previous),
		Intended:        CloneBinary(transaction.Intended),
	}, nil
}

// ownedRollbackArtifact reports whether artifact is a rollback sibling of
// destination. The installer reserves these as destination + ".rollback" plus
// the unique suffix its temporary-file helper appends after a "-".
func ownedRollbackArtifact(destination, artifact string) bool {
	return filepath.Dir(destination) == filepath.Dir(artifact) && strings.HasPrefix(filepath.Base(artifact), filepath.Base(destination)+".rollback-")
}

func restoreTransactionRecord(current *config, path string, previous *Binary) {
	if previous == nil {
		delete(current.Bins, path)
		return
	}
	current.Bins[path] = CloneBinary(previous)
}

// transactionJournal is the durable copy of an in-flight transaction, one file
// per transaction ID next to config.json. Loading overlays journals onto
// config.UnresolvedTransactions. Older journals also carry a "state" field that
// no decision ever used; it is ignored.
type transactionJournal struct {
	Path       string                      `json:"path"`
	Unresolved UnresolvedBinaryTransaction `json:"unresolved"`
}

var transactionIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

func safeTransactionID(id string) bool {
	return transactionIDPattern.MatchString(id)
}

func transactionJournalPath(configPath, transactionID string) string {
	return configPath + ".transaction-" + transactionID + ".json"
}

func writeTransactionJournal(configPath, path string, unresolved *UnresolvedBinaryTransaction) error {
	data, err := json.Marshal(transactionJournal{Path: path, Unresolved: *unresolved})
	if err != nil {
		return err
	}
	return writeFileAtomic(transactionJournalPath(configPath, unresolved.ID), data)
}

func loadTransactionJournals(configPath string, loaded *config) error {
	dir := filepath.Dir(configPath)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	prefix := filepath.Base(configPath) + ".transaction-"
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ".json") {
			continue
		}
		path := filepath.Join(dir, name)
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var journal transactionJournal
		if err := json.Unmarshal(data, &journal); err != nil {
			return fmt.Errorf("read transaction journal %s: %w", path, err)
		}
		if journal.Path == "" || !safeTransactionID(journal.Unresolved.ID) || journal.Unresolved.Intended == nil || filepath.Base(transactionJournalPath(configPath, journal.Unresolved.ID)) != name {
			return fmt.Errorf("invalid transaction journal %s", path)
		}
		if journal.Unresolved.DestinationPath == "" || (journal.Unresolved.ArtifactPath != "" && !ownedRollbackArtifact(journal.Unresolved.DestinationPath, journal.Unresolved.ArtifactPath)) {
			return fmt.Errorf("unsafe transaction journal paths %s", path)
		}
		loaded.UnresolvedTransactions[journal.Path] = &journal.Unresolved
	}
	return nil
}

func removeOwnedTransactionJournal(configPath, path, transactionID string) error {
	journalPath := transactionJournalPath(configPath, transactionID)
	data, err := os.ReadFile(journalPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var journal transactionJournal
	if err := json.Unmarshal(data, &journal); err != nil {
		return err
	}
	if journal.Path != path || journal.Unresolved.ID != transactionID {
		return errTransactionOwnershipMismatch
	}
	return os.Remove(journalPath)
}
