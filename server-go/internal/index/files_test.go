package index

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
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

func TestCompressedReceiptsAndTrigram(t *testing.T) {
	v, err := storage.Open(t.TempDir(), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	i, err := Open(filepath.Join(t.TempDir(), "index.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer i.Close()
	n, err := v.WriteNote("projects/note.md", strings.Repeat("可恢复的日志", 500))
	if err != nil {
		t.Fatal(err)
	}
	if err = i.Reconcile(v); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"恢复", "恢复的日志"} {
		hits, err := i.Search(q, "", 5)
		if err != nil || len(hits) != 1 {
			t.Fatal(q, hits, err)
		}
	}
	if err = i.SaveReceipt("test", "hash", n); err != nil {
		t.Fatal(err)
	}
	raw, err := i.Receipt("test", "hash")
	if err != nil || !strings.Contains(string(raw), n.Content) {
		t.Fatal(err)
	}
}
