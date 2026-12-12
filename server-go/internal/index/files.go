package index

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"chlovoid/server/internal/storage"
	"github.com/google/uuid"
)

// v0 has no source map. Rebuild the derived tables, keeping the idempotency
// ledger. A new epoch makes clients discard old server caches, not their outbox.
func migrate(db *sql.DB) error {
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > 2 {
		return fmt.Errorf("unsupported index version %d", version)
	}
	if _, err := db.Exec("PRAGMA busy_timeout=5000; PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL; PRAGMA foreign_keys=ON; PRAGMA cache_size=-1536; PRAGMA wal_autocheckpoint=512"); err != nil {
		return err
	}
	if version == 2 {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("DROP TABLE IF EXISTS files; DROP TABLE IF EXISTS day_ids; DROP TABLE IF EXISTS search_text; DROP TABLE IF EXISTS search_trigram; DROP TABLE IF EXISTS entries; DROP TABLE IF EXISTS clock;" + schema +
		"CREATE TABLE files(path TEXT PRIMARY KEY,modified INTEGER NOT NULL,size INTEGER NOT NULL,hash TEXT NOT NULL);" +
		"CREATE TABLE day_ids(day TEXT NOT NULL,id TEXT PRIMARY KEY); CREATE INDEX day_lookup ON day_ids(day);" +
		"CREATE INDEX live_memos ON entries(key DESC) WHERE kind='memo' AND payload IS NOT NULL; PRAGMA user_version=2;"); err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT INTO clock(singleton,epoch) VALUES(1,?)", uuid.NewString()); err != nil {
		return err
	}
	return tx.Commit()
}

type stamp struct{ modified, size int64 }

func fingerprint(info fs.FileInfo) stamp { return stamp{info.ModTime().UnixNano(), info.Size()} }

// Reconcile is used at startup, after directory changes and to repair missed events.
// A transaction sees a consistent mapping between source files and indexed entries.
func (i *Index) Reconcile(v *storage.Vault) error {
	tx, err := i.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	known := map[string]stamp{}
	rows, err := tx.Query("SELECT path,modified,size FROM files")
	if err != nil {
		return err
	}
	for rows.Next() {
		var name string
		var s stamp
		if err := rows.Scan(&name, &s.modified, &s.size); err != nil {
			rows.Close()
			return err
		}
		known[name] = s
	}
	if err := rows.Err(); err != nil {
		return err
	}
	var changed []string
	if err := v.WalkMarkdown(func(name string, info fs.FileInfo) error {
		if old, ok := known[name]; !ok || old != fingerprint(info) {
			changed = append(changed, name)
		}
		delete(known, name)
		return nil
	}); err != nil {
		return err
	}
	for name := range known {
		if err := dropFile(tx, name); err != nil {
			return err
		}
	}
	for _, name := range changed {
		if err := refreshFile(tx, v, name); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Update only the explicitly changed sources, before acknowledging a mutation.
func (i *Index) Update(v *storage.Vault, names ...string) error {
	tx, err := i.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, name := range names {
		if name == "" {
			continue
		}
		if err := refreshFile(tx, v, name); err != nil {
			return err
		}
	}
	return tx.Commit()
}
func refreshFile(tx *sql.Tx, v *storage.Vault, name string) error {
	info, err := v.FileInfo(name)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, storage.ErrInvalid) {
		return dropFile(tx, name)
	}
	if err != nil {
		return err
	}
	s := fingerprint(info)
	var hash string
	if storage.MemoPath(name) {
		memos, err := v.Day(name)
		if err != nil {
			return err
		}
		if err := replaceDay(tx, name, memos); err != nil {
			return err
		}
	} else {
		note, err := v.ReadNote(name)
		if errors.Is(err, storage.ErrInvalid) {
			return dropFile(tx, name)
		}
		if err != nil {
			return err
		}
		hash = note.SHA256
		if err := update(tx, entry{"note", name, name, note.Content, storage.Tags(note.Content, strings.HasPrefix(name, "blog/")), note}); err != nil {
			return err
		}
	}
	_, err = tx.Exec("INSERT OR REPLACE INTO files VALUES(?,?,?,?)", name, s.modified, s.size, hash)
	return err
}
func dropFile(tx *sql.Tx, name string) error {
	if storage.MemoPath(name) {
		if err := replaceDay(tx, name, nil); err != nil {
			return err
		}
	} else if storage.ValidateNotePath(name) == nil {
		if err := update(tx, entry{kind: "note", key: name}); err != nil {
			return err
		}
	}
	_, err := tx.Exec("DELETE FROM files WHERE path=?", name)
	return err
}
func replaceDay(tx *sql.Tx, name string, memos []storage.Memo) error {
	rows, err := tx.Query("SELECT id FROM day_ids WHERE day=?", name)
	if err != nil {
		return err
	}
	old := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		old[id] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, m := range memos {
		if seen[m.ID] {
			continue
		}
		seen[m.ID] = true
		if !old[m.ID] {
			result, err := tx.Exec("INSERT OR IGNORE INTO day_ids VALUES(?,?)", name, m.ID)
			if err != nil {
				return err
			}
			if n, _ := result.RowsAffected(); n == 0 {
				continue
			}
		}
		delete(old, m.ID)
		if err := update(tx, entry{"memo", m.ID, "", m.Body, storage.Tags(m.Body, false), m}); err != nil {
			return err
		}
	}
	for id := range old {
		if _, err := tx.Exec("DELETE FROM day_ids WHERE id=?", id); err != nil {
			return err
		}
		if err := update(tx, entry{kind: "memo", key: id}); err != nil {
			return err
		}
	}
	return nil
}

func (i *Index) Summaries() ([]storage.Note, error) {
	rows, err := i.db.Query("SELECT path,hash,modified FROM files WHERE hash<>'' ORDER BY path")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var notes []storage.Note
	for rows.Next() {
		var note storage.Note
		var ns int64
		if err := rows.Scan(&note.Path, &note.SHA256, &ns); err != nil {
			return nil, err
		}
		note.UpdatedAt = time.Unix(0, ns).UTC()
		notes = append(notes, note)
	}
	return notes, rows.Err()
}

// CheckDay covers a retry after a durable file rename but a failed index commit.
func (i *Index) CheckDay(v *storage.Vault, name string) error {
	var old stamp
	err := i.db.QueryRow("SELECT modified,size FROM files WHERE path=?", name).Scan(&old.modified, &old.size)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	info, statErr := v.FileInfo(name)
	if errors.Is(statErr, fs.ErrNotExist) && errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if statErr == nil && err == nil && old == fingerprint(info) {
		return nil
	}
	return i.Update(v, name)
}

func (i *Index) Ready(ctx context.Context) bool {
	var rev int64
	return i.db.QueryRowContext(ctx, "SELECT revision FROM clock WHERE singleton=1").Scan(&rev) == nil
}
