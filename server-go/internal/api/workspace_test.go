package api_test

import (
	"chlovoid/server/internal/storage"
	syncsvc "chlovoid/server/internal/sync"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestHistoryMoveAndRestore(t *testing.T) {
	h, _, _ := fixture(t)
	call(t, h, "POST", "/api/folders", map[string]string{"path": "projects/archive"}, 201)
	route := "/api/notes/projects/a.md"
	before := value[syncsvc.Result](t, call(t, h, "PUT", route, map[string]string{"content": "old"}, 200))
	after := value[syncsvc.Result](t, call(t, h, "PUT", route, map[string]string{"content": "![a](../assets/test.jpg)", "base_sha256": before.Note.SHA256}, 200))
	items := value[[]storage.Version](t, call(t, h, "GET", "/api/history?path=projects/a.md", nil, 200))
	if len(items) != 1 {
		t.Fatal(items)
	}
	data := value[map[string]string](t, call(t, h, "GET", "/api/history?path=projects/a.md&id="+items[0].ID, nil, 200))
	if data["content"] != "old" {
		t.Fatal(data)
	}
	dest := "projects/archive/b.md"
	move := map[string]string{"from": "projects/a.md", "to": dest, "base": before.Note.SHA256}
	call(t, h, "POST", "/api/move", move, 400)
	move["base"] = after.Note.SHA256
	note := value[storage.Note](t, call(t, h, "POST", "/api/move", move, 200))
	if note.Content != "![a](../../assets/test.jpg)" {
		t.Fatal(note)
	}
	call(t, h, "DELETE", "/api/notes/"+dest, map[string]string{"base_sha256": note.SHA256}, 200)
	trash := value[[]storage.Version](t, call(t, h, "GET", "/api/history?trash=1", nil, 200))
	if len(trash) != 2 {
		t.Fatal(trash)
	}
	data = value[map[string]string](t, call(t, h, "GET", "/api/history?trash=1&id="+trash[0].ID, nil, 200))
	call(t, h, "PUT", "/api/notes/"+dest, data, 200)
	call(t, h, "POST", "/api/folders", map[string]string{"path": "projects/../../escape"}, 400)
	call(t, h, "GET", "/api/history?path=projects/../../escape.md", nil, 400)
}
func TestPublishGuard(t *testing.T) {
	h, _, v := fixture(t)
	dir := t.TempDir()
	t.Setenv("CHLOVOID_PUBLISH_DIR", dir)
	t.Setenv("CHLOVOID_PUBLISH_GIT", "")
	t.Setenv("CHLOVOID_PUBLISH_PUSH", "")
	for _, draft := range []string{"true", "false"} {
		note, err := v.WriteNote("blog/post.md", "---\ntitle: test\ndate: 2026-01-01\ntags: []\ndraft: "+draft+"\n---\nbody")
		if err != nil {
			t.Fatal(err)
		}
		status := 200
		if draft == "true" {
			status = 400
		}
		call(t, h, "POST", "/api/publish", map[string]string{"path": note.Path, "base": note.SHA256}, status)
	}
	if _, err := os.Stat(filepath.Join(dir, "post.md")); err != nil {
		t.Fatal(err)
	}
}

func TestAssistUsesOnlyExplicitInput(t *testing.T) {
	h, _, _ := fixture(t)
	t.Setenv("CHLOVOID_AI_URL", "")
	input := map[string]string{"task": "润色", "text": "test"}
	call(t, h, "POST", "/api/assist", input, 403)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Messages []struct{ Content string } }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Messages) != 2 || req.Messages[1].Content != "test" || r.Header.Get("Authorization") != "Bearer local-test" {
			t.Error("unexpected model input")
		}
		w.Write([]byte("{\"choices\":[{\"message\":{\"content\":\"ok\"}}]}"))
	}))
	defer model.Close()
	t.Setenv("CHLOVOID_AI_URL", model.URL)
	t.Setenv("CHLOVOID_AI_KEY", "local-test")
	t.Setenv("CHLOVOID_AI_MODEL", "test")
	answer := value[map[string]string](t, call(t, h, "POST", "/api/assist", input, 200))
	if answer["text"] != "ok" {
		t.Fatal(answer)
	}
}

func TestPublishCopiesOnlyLinkedAssets(t *testing.T) {
	h, _, v := fixture(t)
	dir := t.TempDir()
	t.Setenv("CHLOVOID_PUBLISH_DIR", dir)
	t.Setenv("CHLOVOID_PUBLISH_GIT", "")
	t.Setenv("CHLOVOID_PUBLISH_PUSH", "")
	linked, err := v.WriteAsset([]byte{255, 216, 255, 1})
	if err != nil {
		t.Fatal(err)
	}
	other, err := v.WriteAsset([]byte{255, 216, 255, 2})
	if err != nil {
		t.Fatal(err)
	}
	note, err := v.WriteNote("blog/sub/post.md", "---\ntitle: test\ndate: 2026-01-01\ntags: []\ndraft: false\n---\n![img](../../"+linked+")")
	if err != nil {
		t.Fatal(err)
	}
	call(t, h, "POST", "/api/publish", map[string]string{"path": note.Path, "base": note.SHA256}, 200)
	if _, err := os.Stat(filepath.Join(dir, "sub", linked)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "sub", other)); !os.IsNotExist(err) {
		t.Fatal("unlinked asset copied")
	}
}

func TestPublishCannotFollowSymlink(t *testing.T) {
	h, _, v := fixture(t)
	dir, other := t.TempDir(), t.TempDir()
	t.Setenv("CHLOVOID_PUBLISH_DIR", dir)
	t.Setenv("CHLOVOID_PUBLISH_GIT", "")
	t.Setenv("CHLOVOID_PUBLISH_PUSH", "")
	if err := os.Symlink(other, filepath.Join(dir, "sub")); err != nil {
		t.Skip(err)
	}
	note, err := v.WriteNote("blog/sub/post.md", "---\ntitle: test\ndate: 2026-01-01\ntags: []\ndraft: false\n---\nbody")
	if err != nil {
		t.Fatal(err)
	}
	call(t, h, "POST", "/api/publish", map[string]string{"path": note.Path, "base": note.SHA256}, 400)
	if _, err := os.Stat(filepath.Join(other, "post.md")); !os.IsNotExist(err) {
		t.Fatal("symlink followed")
	}
}
