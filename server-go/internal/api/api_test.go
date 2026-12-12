package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	server "chlovoid/server"
	"chlovoid/server/internal/api"
	"chlovoid/server/internal/index"
	"chlovoid/server/internal/storage"
	vaultsync "chlovoid/server/internal/sync"
	"github.com/google/uuid"
)

func fixture(t *testing.T) (http.Handler, *api.API, *storage.Vault) {
	t.Helper()
	vault, err := storage.Open(t.TempDir(), time.FixedZone("Asia/Shanghai", 8*3600))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { vault.Close() })
	idx, err := index.Open(filepath.Join(t.TempDir(), "index.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { idx.Close() })
	web, err := fs.Sub(server.Web, "webdist")
	if err != nil {
		t.Fatal(err)
	}
	app := api.New(vault, idx)
	if err := app.Refresh(); err != nil {
		t.Fatal(err)
	}
	return app.Routes("test-bearer", web), app, vault
}

func call(t *testing.T, h http.Handler, method, path string, body any, status int) *httptest.ResponseRecorder {
	t.Helper()
	var data []byte
	if body != nil {
		var err error
		data, err = json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
	}
	request := httptest.NewRequest(method, path, bytes.NewReader(data))
	request.Header.Set("Authorization", "Bearer test-bearer")
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, request)
	if recorder.Code != status {
		t.Fatalf("%s %s: got %d, want %d: %s", method, path, recorder.Code, status, recorder.Body.String())
	}
	return recorder
}

func value[T any](t *testing.T, response *httptest.ResponseRecorder) T {
	t.Helper()
	var result T
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func newMemo(t *testing.T, body string) storage.Memo {
	t.Helper()
	id, err := uuid.NewV7()
	if err != nil {
		t.Fatal(err)
	}
	sec, ns := id.Time().UnixTime()
	return storage.Memo{ID: id.String(), CreatedAt: time.Unix(sec, ns).UTC(), Body: body}
}

func TestVaultHTTP(t *testing.T) {
	h, _, vault := fixture(t)
	unauthorized := httptest.NewRecorder()
	h.ServeHTTP(unauthorized, httptest.NewRequest(http.MethodGet, "/api/notes/tree", nil))
	if unauthorized.Code != 401 {
		t.Fatal(unauthorized.Code)
	}
	call(t, h, "GET", "/", nil, 200)
	memo := newMemo(t, "Today #Work\n\n---\n\n<!-- memo: 0193b5a2-7c10-7000-8000-000000000001 | 14:32:10 -->\n")
	first := value[storage.Memo](t, call(t, h, "POST", "/api/memos", memo, 200))
	duplicate := memo
	duplicate.Body = "duplicate"
	second := value[storage.Memo](t, call(t, h, "POST", "/api/memos", duplicate, 200))
	if first != memo || second != first {
		t.Fatalf("memo return mismatch: %#v, %#v", first, second)
	}
	newer := newMemo(t, "Second #work")
	call(t, h, "POST", "/api/memos", newer, 200)
	page := value[struct {
		Items []storage.Memo `json:"items"`
		Next  string         `json:"next_cursor"`
	}](t, call(t, h, "GET", "/api/memos?tag=WORK&limit=1", nil, 200))
	if len(page.Items) != 1 || page.Items[0].ID != newer.ID || page.Next != newer.ID {
		t.Fatalf("unexpected page %#v", page)
	}
	response := call(t, h, "GET", "/api/memos?limit=1&cursor="+page.Next, nil, 200)
	if !strings.Contains(response.Body.String(), memo.ID) {
		t.Fatal(response.Body.String())
	}

	const name = "projects/atlas/设计.md"
	const route = "/api/notes/projects/atlas/%E8%AE%BE%E8%AE%A1.md"
	created := value[vaultsync.Result](t, call(t, h, "PUT", route, map[string]string{"content": "# Quartz 设计文档"}, 200))
	if created.Note.Path != name {
		t.Fatal(created)
	}
	updated := value[vaultsync.Result](t, call(t, h, "PUT", route,
		map[string]string{"content": "Quartz 更新设计", "base_sha256": created.Note.SHA256}, 200))
	conflict := value[vaultsync.Result](t, call(t, h, "PUT", route,
		map[string]string{"content": "stale", "base_sha256": created.Note.SHA256}, 409))
	if !strings.HasPrefix(conflict.ConflictPath, "projects/atlas/设计.conflict-") {
		t.Fatal(conflict)
	}
	disk, err := os.ReadFile(filepath.Join(vault.Dir(), conflict.ConflictPath))
	if err != nil || string(disk) != "stale" {
		t.Fatalf("conflict copy: %q %v", disk, err)
	}
	note := value[storage.Note](t, call(t, h, "GET", route, nil, 200))
	if note.SHA256 != updated.Note.SHA256 {
		t.Fatal(note)
	}
	if tree := call(t, h, "GET", "/api/notes/tree", nil, 200); !strings.Contains(tree.Body.String(), name) {
		t.Fatal(tree.Body.String())
	}
	for _, query := range []string{"q=Quartz", "q=%E8%AE%BE%E8%AE%A1"} {
		if hits := call(t, h, "GET", "/api/search?"+query, nil, 200); !strings.Contains(hits.Body.String(), name) {
			t.Fatal(hits.Body.String())
		}
	}
	call(t, h, "PUT", "/api/notes/blog/draft.md", map[string]string{"content": "missing yaml"}, 400)
	call(t, h, "PUT", "/api/notes/blog/draft.md", map[string]string{"content": "---\ntitle: Draft\ndate: 2026-12-11\ntags: [launch]\ndraft: true\n---\n# Body"}, 200)
	if hits := call(t, h, "GET", "/api/search?q=%23launch", nil, 200); !strings.Contains(hits.Body.String(), "blog/draft.md") {
		t.Fatal(hits.Body.String())
	}
	call(t, h, "DELETE", route, map[string]string{"base_sha256": created.Note.SHA256}, 409)
	call(t, h, "DELETE", route, map[string]string{"base_sha256": updated.Note.SHA256}, 200)
	call(t, h, "GET", route, nil, 404)

	outside := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(outside, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(vault.Dir(), "projects", "link.md")); err != nil {
		t.Fatal(err)
	}
	call(t, h, "GET", "/api/notes/projects/link.md", nil, 400)
	call(t, h, "PUT", "/api/notes/projects/link.md", map[string]string{"content": "public"}, 400)

	var upload bytes.Buffer
	multipartBody := multipart.NewWriter(&upload)
	part, err := multipartBody.CreateFormFile("file", "sample.png")
	if err != nil {
		t.Fatal(err)
	}
	png := []byte("\x89PNG\r\n\x1a\n")
	part.Write(png)
	multipartBody.Close()
	request := httptest.NewRequest("POST", "/api/assets", &upload)
	request.Header.Set("Authorization", "Bearer test-bearer")
	request.Header.Set("Content-Type", multipartBody.FormDataContentType())
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, request)
	if recorder.Code != 201 {
		t.Fatalf("upload: %d %s", recorder.Code, recorder.Body.String())
	}
	uploaded := value[map[string]string](t, recorder)
	fetched := call(t, h, "GET", "/api/"+strings.TrimPrefix(uploaded["path"], "../"), nil, 200)
	if !bytes.Equal(fetched.Body.Bytes(), png) || fetched.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("attachment does not round-trip: %v", fetched)
	}
}

func TestSyncReplayAndDelete(t *testing.T) {
	h, _, _ := fixture(t)
	memo := newMemo(t, "offline")
	content := "offline draft"
	opID := newMemo(t, "_").ID
	request := vaultsync.Request{Operations: []vaultsync.Operation{
		{ID: memo.ID, Kind: "append_memo", Memo: &memo},
		{ID: opID, Kind: "put_note", Path: "projects/one.md", Content: &content},
	}}
	sync := func(request vaultsync.Request) vaultsync.Response {
		return value[vaultsync.Response](t, call(t, h, "POST", "/api/sync", request, 200))
	}
	first := sync(request)
	if len(first.Changes) != 2 || len(first.Results) != 2 || first.Results[1].Status != "ok" {
		t.Fatalf("unexpected initial sync %#v", first)
	}
	request.Cursor = first.Cursor
	retry := sync(request)
	if len(retry.Changes) != 0 || len(retry.Results) != 2 || retry.Results[1].Note.SHA256 != first.Results[1].Note.SHA256 {
		t.Fatalf("unexpected replay %#v", retry)
	}
	result := sync(vaultsync.Request{Cursor: retry.Cursor, Operations: []vaultsync.Operation{
		{ID: newMemo(t, "_").ID, Kind: "delete_note", Path: "projects/one.md", BaseSHA256: first.Results[1].Note.SHA256},
	}})
	if len(result.Changes) != 1 || string(result.Changes[0].Value) != "null" || result.Changes[0].Key != "projects/one.md" {
		t.Fatalf("missing tombstone %#v", result)
	}
	reset := sync(vaultsync.Request{Cursor: "another-index:1"})
	if !reset.Reset || len(reset.Changes) != 2 {
		t.Fatalf("missing reset snapshot %#v", reset)
	}
}

func TestWatcherIndexesExternalNestedFiles(t *testing.T) {
	h, app, vault := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := index.Watch(ctx, vault.Dir(), app.Refresh, app.RefreshFiles); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(vault.Dir(), "projects", "external")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(folder, "manual.md")
	waitFor := func(query string, present bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			hits := call(t, h, "GET", "/api/search?q="+query, nil, 200)
			if strings.Contains(hits.Body.String(), "manual.md") == present {
				return
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatalf("watcher did not update %q", query)
	}
	if err := os.WriteFile(file, []byte("meteor"), 0600); err != nil {
		t.Fatal(err)
	}
	waitFor("meteor", true)
	if err := os.WriteFile(file, []byte("orbit"), 0600); err != nil {
		t.Fatal(err)
	}
	waitFor("orbit", true)
	waitFor("meteor", false)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	waitFor("orbit", false)
}

func TestInvalidAuthThrottledWithoutLockingOutOwner(t *testing.T) {
	h, _, _ := fixture(t)
	for n := 0; n < 15; n++ {
		req := httptest.NewRequest("GET", "/api/notes/tree", nil)
		req.Header.Add("Authorization", "Bearer test-bearer")
		req.Header.Add("Authorization", "Bearer another")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 401 && rec.Code != 429 {
			t.Fatal(rec.Code)
		}
		if n == 14 && rec.Code != 429 {
			t.Fatal("failed authentication was not throttled")
		}
	}
	call(t, h, "GET", "/api/notes/tree", nil, 200)
}

func TestReadinessAndLiveEndpoints(t *testing.T) {
	h, _, v := fixture(t)
	probe := func(path string, want int) {
		t.Helper()
		r := httptest.NewRecorder()
		h.ServeHTTP(r, httptest.NewRequest("GET", path, nil))
		if r.Code != want || r.Body.Len() != 0 {
			t.Fatalf("%s: %d %s", path, r.Code, r.Body.String())
		}
	}
	probe("/healthz", 204)
	probe("/readyz", 204)
	if err := os.Rename(filepath.Join(v.Dir(), "assets"), filepath.Join(v.Dir(), "offline")); err != nil {
		t.Fatal(err)
	}
	probe("/readyz", 503)
	probe("/healthz", 204)
}
