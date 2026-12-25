//go:build !js

package skills

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

const (
	txnOwner        = "kaji-skills-transaction"
	txnManifestName = "transaction.json"
	txnPhaseCapture = "capturing"
	txnPhaseApply   = "converging"
)

// txnEntry is one live skill directory captured before a save mutates it. BackupPath is empty when the directory did not exist, so rollback deletes whatever the save created there.
type txnEntry struct {
	LivePath   string `json:"livePath"`
	BackupPath string `json:"backupPath,omitempty"`
}

type txnManifest struct {
	Owner   string     `json:"owner"`
	Version int        `json:"version"`
	Phase   string     `json:"phase"`
	Entries []txnEntry `json:"entries"`
}

// transaction backs up every skill directory a save may mutate so a failed or superseded save, or a daemon that died mid-save, puts the directories back exactly as they were.
type transaction struct {
	dir      string
	manifest txnManifest
}

func txnRoot(stateDir string) string { return filepath.Join(stateDir, "skills-transactions") }

// beginTransaction captures the live directory of each named skill under each install root.
func beginTransaction(stateDir string, roots []string, names []string) (*transaction, error) {
	dir := filepath.Join(txnRoot(stateDir), strconv.FormatInt(time.Now().UnixNano(), 36))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	t := &transaction{dir: dir, manifest: txnManifest{Owner: txnOwner, Version: 1, Phase: txnPhaseCapture}}
	if err := t.write(); err != nil {
		return nil, err
	}
	for ri, root := range roots {
		for _, name := range names {
			live := filepath.Join(root, name)
			entry := txnEntry{LivePath: live}
			if info, err := os.Lstat(live); err == nil && info.IsDir() {
				backup := filepath.Join("backup", strconv.Itoa(ri), name)
				if err := copyTree(live, filepath.Join(dir, backup)); err != nil {
					_ = os.RemoveAll(dir)
					return nil, fmt.Errorf("back up %s: %w", live, err)
				}
				entry.BackupPath = backup
			} else if err == nil {
				// A non-directory occupies the skill path; it is not ours, so the save must not touch it.
				_ = os.RemoveAll(dir)
				return nil, fmt.Errorf("%s exists and is not a directory", live)
			}
			t.manifest.Entries = append(t.manifest.Entries, entry)
		}
	}
	t.manifest.Phase = txnPhaseApply
	if err := t.write(); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	return t, nil
}

func (t *transaction) write() error {
	b, err := json.MarshalIndent(t.manifest, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(t.dir, txnManifestName), append(b, '\n'), 0o600)
}

// commit drops the backups once the save has converged.
func (t *transaction) commit() error { return os.RemoveAll(t.dir) }

// rollback restores every captured directory and then drops the backups.
func (t *transaction) rollback() error {
	var first error
	for _, e := range t.manifest.Entries {
		if err := os.RemoveAll(e.LivePath); err != nil && first == nil {
			first = err
			continue
		}
		if e.BackupPath == "" {
			continue
		}
		if err := copyTree(filepath.Join(t.dir, e.BackupPath), e.LivePath); err != nil && first == nil {
			first = err
		}
	}
	if first != nil {
		// Keep the backups so the next operation retries the restore.
		return first
	}
	return os.RemoveAll(t.dir)
}

// recoverTransactions rolls back saves interrupted mid-apply and discards ones that never started applying. Directories without a readable manifest of ours are left alone.
func recoverTransactions(stateDir string) error {
	return recoverTransactionsAt(txnRoot(stateDir))
}

func recoverTransactionsAt(root string) error {
	if st := statFast(root); !st.exists || !st.isDir {
		return nil
	}
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var first error
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(root, e.Name())
		b, err := os.ReadFile(filepath.Join(dir, txnManifestName))
		if err != nil {
			continue
		}
		var m txnManifest
		if json.Unmarshal(b, &m) != nil || m.Owner != txnOwner || m.Version != 1 {
			continue
		}
		t := &transaction{dir: dir, manifest: m}
		switch m.Phase {
		case txnPhaseApply:
			if err := t.rollback(); err != nil && first == nil {
				first = err
			}
		default:
			if err := os.RemoveAll(dir); err != nil && first == nil {
				first = err
			}
		}
	}
	return first
}
