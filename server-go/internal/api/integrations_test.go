package api

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestGitBackupScope(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		data, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%q: %v %s", args, err, data)
		}
		return string(data)
	}
	run("init", "-q")
	run("config", "user.email", "test@example.invalid")
	run("config", "user.name", "Local test")
	run("config", "commit.gpgSign", "false")
	for _, area := range []string{"projects", "blog", "assets", "memos"} {
		if err := os.Mkdir(filepath.Join(dir, area), 0700); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(dir, "projects/a.md"), []byte("test"), 0600)
	os.WriteFile(filepath.Join(dir, "out-of-scope"), []byte("ignore"), 0600)
	run("add", "out-of-scope")
	for i := 0; i < 2; i++ {
		if err := commit(context.Background(), dir, false, "projects", "blog", "assets", "memos"); err != nil {
			t.Fatal(err)
		}
	}
	if got := run("ls-tree", "-r", "--name-only", "HEAD"); got != "projects/a.md\n" {
		t.Fatal(got)
	}
}
