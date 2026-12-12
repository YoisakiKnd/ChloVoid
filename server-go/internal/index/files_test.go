package index

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"chlovoid/server/internal/storage"
)

func TestLegacyMigrationAndCrashWindow(t *testing.T) {
	dir := t.TempDir()
	vault, err := storage.Open(dir, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	file := filepath.Join(t.TempDir(), "index.sqlite")
	legacy, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = legacy.Exec(schema + "INSERT INTO clock VALUES(1,'previous',20); INSERT INTO receipts VALUES('one','hash','{}');"); err != nil {
		t.Fatal(err)
	}
	legacy.Close()
	index, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := index.Receipt("one", "hash"); err != nil || string(b) != "{}" {
		t.Fatal(err, string(b))
	}
	if err = index.Reconcile(vault); err != nil {
		t.Fatal(err)
	}
	// A rename reached disk but no corresponding SQLite update survived.
	_, err = vault.WriteNote("projects/missed.md", "recovered")
	if err != nil {
		t.Fatal(err)
	}
	index.Close()
	index, err = Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	if err = index.Reconcile(vault); err != nil {
		t.Fatal(err)
	}
	page, err := index.Changes("previous:20", 64)
	if err != nil || !page.Reset || len(page.Changes) != 1 {
		t.Fatal(err, page)
	}
	if err = index.Reconcile(vault); err != nil {
		t.Fatal(err)
	}
	replay, err := index.Changes(page.Cursor, 64)
	if err != nil || len(replay.Changes) != 0 {
		t.Fatal(err, replay)
	}
	if err = os.Remove(filepath.Join(dir, "projects/missed.md")); err != nil {
		t.Fatal(err)
	}
	if err = index.Reconcile(vault); err != nil {
		t.Fatal(err)
	}
	delta, err := index.Changes(page.Cursor, 64)
	if err != nil || len(delta.Changes) != 1 || delta.Changes[0].Value != nil {
		t.Fatal(err, delta)
	}
}
