package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"chlovoid/server/internal/index"
	"chlovoid/server/internal/storage"
	vaultsync "chlovoid/server/internal/sync"
	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
)

type API struct {
	photoMu sync.Mutex
	service vaultsync.Service
	mu      sync.Mutex
}

func New(vault *storage.Vault, catalog *index.Index) *API {
	return &API{service: vaultsync.Service{Vault: vault, Index: catalog}}
}

func (a *API) Refresh() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.refreshLocked()
}

func (a *API) RefreshFiles(names ...string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.service.Index.Update(a.service.Vault, names...)
}

func (a *API) refreshLocked() error { return a.service.Index.Reconcile(a.service.Vault) }

func (a *API) Routes(token string, web fs.FS) *echo.Echo {
	e := echo.New()
	e.HideBanner = true
	e.HidePort = true
	e.Use(observability)
	e.GET("/healthz", health)
	e.GET("/readyz", a.ready)
	e.HTTPErrorHandler = func(err error, c echo.Context) {
		if c.Response().Committed {
			return
		}
		code, message := http.StatusInternalServerError, "internal server error"
		var httpErr *echo.HTTPError
		var tooLarge *http.MaxBytesError
		switch {
		case errors.Is(err, syscall.ENOSPC):
			code, message = 507, "storage full"
		case errors.As(err, &tooLarge):
			code, message = 413, "request too large"
		case errors.As(err, &httpErr):
			code = httpErr.Code
			message = fmt.Sprint(httpErr.Message)
		case errors.Is(err, storage.ErrInvalid):
			code, message = http.StatusBadRequest, err.Error()
		case errors.Is(err, fs.ErrNotExist):
			code, message = http.StatusNotFound, "file not found"
		default:
			slog.Error("request failed", "type", fmt.Sprintf("%T", err))
		}
		_ = c.JSON(code, echo.Map{"error": message})
	}
	csp := contentPolicy(web)
	e.Use(func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			header := c.Response().Header()
			header.Set("X-Content-Type-Options", "nosniff")
			header.Set("Referrer-Policy", "no-referrer")
			header.Set("Content-Security-Policy", csp)
			return next(c)
		}
	})
	group := e.Group("/api", bearer(token), budget())
	group.POST("/memos", a.postMemo)
	group.GET("/memos", a.listMemos)
	group.GET("/notes/tree", a.tree)
	group.GET("/history", a.history)
	group.POST("/move", a.move)
	group.POST("/folders", a.folder)
	group.GET("/links", a.links)
	group.POST("/publish", a.publish)
	group.POST("/assist", assist)
	group.GET("/notes/*", a.getNote)
	group.PUT("/notes/*", a.putNote)
	group.DELETE("/notes/*", a.deleteNote)
	group.POST("/assets", a.upload)
	group.PUT("/assets/*", a.photo)
	group.GET("/assets/*", a.download)
	group.GET("/search", a.search)
	group.POST("/sync", a.exchange)
	e.GET("/", echo.WrapHandler(http.FileServer(http.FS(web))))
	e.GET("/_app/*", staticAssets(web))
	e.GET("/favicon.svg", echo.WrapHandler(http.FileServer(http.FS(web))))
	return e
}

var inlineScript = regexp.MustCompile(`(?s)<script>(.*?)</script>`)

// SvelteKit emits a small inline bootstrap in the embedded HTML.
func contentPolicy(web fs.FS) string {
	indexHTML, _ := fs.ReadFile(web, "index.html")
	policy := "default-src 'self'; script-src 'self'"
	for _, script := range inlineScript.FindAllSubmatch(indexHTML, -1) {
		hash := sha256.Sum256(script[1])
		policy += " 'sha256-" + base64.StdEncoding.EncodeToString(hash[:]) + "'"
	}
	return policy + "; style-src 'self' 'unsafe-inline'; font-src 'self' data:; img-src 'self' blob: data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'"
}

func bearer(token string) echo.MiddlewareFunc {
	failures := bucket{burst: 12, rate: 1}
	want := sha256.Sum256([]byte(token))
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			c.Response().Header().Set("Cache-Control", "no-store")
			header := c.Request().Header.Get(echo.HeaderAuthorization)
			scheme, credential, found := strings.Cut(header, " ")
			got := sha256.Sum256([]byte(credential))
			if len(c.Request().Header.Values(echo.HeaderAuthorization)) != 1 || !found || !strings.EqualFold(scheme, "Bearer") || credential == "" ||
				token == "" || subtle.ConstantTimeCompare(want[:], got[:]) != 1 {
				if !failures.allow(time.Now()) {
					return limited(c)
				}
				c.Response().Header().Set("WWW-Authenticate", "Bearer")
				return echo.NewHTTPError(http.StatusUnauthorized, "bearer token required")
			}
			return next(c)
		}
	}
}

func decode(c echo.Context, dest any, limit int64) error {
	decoder := json.NewDecoder(http.MaxBytesReader(c.Response(), c.Request().Body, limit))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dest); err != nil {
		return badBody(err)
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != io.EOF {
		return badBody(err)
	}
	return nil
}

func badBody(err error) error {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		return echo.NewHTTPError(http.StatusRequestEntityTooLarge, "request exceeds size limit")
	}
	return echo.NewHTTPError(http.StatusBadRequest, "invalid request body")
}

func pageLimit(c echo.Context, defaultValue int) (int, error) {
	value := c.QueryParam("limit")
	if value == "" {
		return defaultValue, nil
	}
	n, err := strconv.Atoi(value)
	if err != nil || n < 1 || n > 100 {
		return 0, fmt.Errorf("%w: limit must be between 1 and 100", storage.ErrInvalid)
	}
	return n, nil
}

func (a *API) postMemo(c echo.Context) error {
	var memo storage.Memo
	if err := decode(c, &memo, storage.MaxMarkdown*6+1024); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()

	stored, err := a.service.Memo(memo, make(map[string]storage.Memo))
	if err != nil {
		return err
	}

	return c.JSON(http.StatusOK, stored)
}

func (a *API) listMemos(c echo.Context) error {
	limit, err := pageLimit(c, 30)
	if err != nil {
		return err
	}
	cursor := c.QueryParam("cursor")
	if cursor != "" {
		if err := storage.ValidateID(cursor); err != nil {
			return err
		}
	}
	memos, err := a.service.Index.Memos(cursor, index.NormalizeTag(c.QueryParam("tag")), limit+1)
	if err != nil {
		return err
	}
	next := ""
	if len(memos) > limit {
		memos = memos[:limit]
		next = memos[limit-1].ID
	}
	return c.JSON(http.StatusOK, echo.Map{"items": memos, "next_cursor": next})
}

type treeNode struct {
	Name      string      `json:"name"`
	Path      string      `json:"path"`
	Type      string      `json:"type"`
	SHA256    string      `json:"sha256,omitempty"`
	UpdatedAt *time.Time  `json:"updated_at,omitempty"`
	Children  []*treeNode `json:"children,omitempty"`
}

func (a *API) tree(c echo.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	notes, err := a.service.Index.Summaries()
	if err != nil {
		return err
	}
	roots := []*treeNode{{Name: "projects", Path: "projects", Type: "directory"}, {Name: "blog", Path: "blog", Type: "directory"}}
	directories := map[string]*treeNode{"projects": roots[0], "blog": roots[1]}
	dirs, err := a.service.Vault.Folders()
	if err != nil {
		return err
	}
	for _, folder := range dirs {
		parent := directories[path.Dir(folder)]
		dir := &treeNode{Name: path.Base(folder), Path: folder, Type: "directory"}
		directories[folder] = dir
		parent.Children = append(parent.Children, dir)
	}
	for _, note := range notes {
		folder := ""
		parts := strings.Split(note.Path, "/")
		for _, name := range parts[:len(parts)-1] {
			child := path.Join(folder, name)
			if directories[child] == nil {
				dir := &treeNode{Name: name, Path: child, Type: "directory"}
				directories[child] = dir
				directories[folder].Children = append(directories[folder].Children, dir)
			}
			folder = child
		}
		directories[folder].Children = append(directories[folder].Children, &treeNode{
			Name: path.Base(note.Path), Path: note.Path, Type: "file", SHA256: note.SHA256, UpdatedAt: &note.UpdatedAt,
		})
	}
	for _, directory := range directories {
		slices.SortFunc(directory.Children, func(a, b *treeNode) int {
			if a.Type != b.Type {
				return strings.Compare(a.Type, b.Type)
			}
			return strings.Compare(a.Name, b.Name)
		})
	}
	return c.JSON(http.StatusOK, echo.Map{"items": roots})
}

func (a *API) getNote(c echo.Context) error {
	note, err := a.service.Vault.ReadNote(c.Param("*"))
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, note)
}

type noteInput struct {
	Content    *string `json:"content"`
	BaseSHA256 string  `json:"base_sha256"`
}

func (a *API) putNote(c echo.Context) error {
	var input noteInput
	if err := decode(c, &input, storage.MaxMarkdown*6+1024); err != nil {
		return err
	}
	return a.noteMutation(c, "put_note", input)
}

func (a *API) deleteNote(c echo.Context) error {
	if c.Request().ContentLength == 0 {
		return a.noteMutation(c, "delete_note", noteInput{BaseSHA256: strings.Trim(c.Request().Header.Get("If-Match"), "\"")})
	}
	var input noteInput
	if err := decode(c, &input, 1024); err != nil {
		return err
	}
	return a.noteMutation(c, "delete_note", input)
}

func (a *API) noteMutation(c echo.Context, kind string, input noteInput) error {
	id, err := uuid.NewV7()
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	result, err := a.service.Note(vaultsync.Operation{
		ID: id.String(), Kind: kind, Path: c.Param("*"), Content: input.Content, BaseSHA256: input.BaseSHA256,
	})
	if err != nil {
		return err
	}

	if result.Status == "conflict" {
		return c.JSON(http.StatusConflict, result)
	}
	return c.JSON(http.StatusOK, result)
}

func (a *API) upload(c echo.Context) error {
	c.Request().Body = http.MaxBytesReader(c.Response(), c.Request().Body, storage.MaxAsset+(1<<16))
	reader, err := c.Request().MultipartReader()
	if err != nil {
		return badBody(err)
	}
	for {
		part, err := reader.NextPart()
		if err != nil {
			return badBody(err)
		}
		if part.FormName() != "file" {
			part.Close()
			continue
		}
		name, err := a.service.Vault.StreamAsset(part)
		if err != nil {
			return err
		}
		return c.JSON(http.StatusCreated, echo.Map{"path": "../" + name})
	}
}

func (a *API) download(c echo.Context) error {
	name := "assets/" + c.Param("*")
	f, err := a.service.Vault.OpenAsset(name)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	contentType := map[string]string{
		".png": "image/png", ".jpg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp", ".avif": "image/avif",
	}[path.Ext(name)]
	if contentType == "" {
		contentType = "application/octet-stream"
		c.Response().Header().Set("Content-Disposition", "attachment")
	}
	c.Response().Header().Set(echo.HeaderContentType, contentType)
	http.ServeContent(c.Response(), c.Request(), path.Base(name), info.ModTime(), f)
	return nil
}

func (a *API) search(c echo.Context) error {
	limit, err := pageLimit(c, 40)
	if err != nil {
		return err
	}
	q := strings.TrimSpace(c.QueryParam("q"))
	tag := index.NormalizeTag(c.QueryParam("tag"))
	if tag == "" && strings.HasPrefix(q, "#") && len(strings.Fields(q)) == 1 {
		tag, q = index.NormalizeTag(q), ""
	}
	if len(q) > 512 || len(tag) > 128 || (q == "" && tag == "") {
		return fmt.Errorf("%w: provide a search query or tag", storage.ErrInvalid)
	}
	hits, err := a.service.Index.Search(q, tag, limit)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, echo.Map{"items": hits})
}

func (a *API) exchange(c echo.Context) error {
	var request vaultsync.Request
	if err := decode(c, &request, 16<<20); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	response, err := a.service.Exchange(request)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, response)
}

func (a *API) photo(c echo.Context) error {
	a.photoMu.Lock()
	defer a.photoMu.Unlock()
	if err := a.service.Vault.StreamPhoto("assets/"+c.Param("*"), c.Request().Body); err != nil {
		return err
	}
	return c.NoContent(http.StatusNoContent)
}

func (a *API) history(c echo.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	items, err := a.service.Vault.History(c.QueryParam("path"), c.QueryParam("trash") == "1")
	if err != nil {
		return err
	}
	if id := c.QueryParam("id"); id != "" {
		for _, item := range items {
			if item.ID == id {
				content, err := a.service.Vault.VersionContent(item)
				if err != nil {
					return err
				}
				return c.JSON(200, echo.Map{"content": content})
			}
		}
		return fs.ErrNotExist
	}
	return c.JSON(200, items)
}

func (a *API) folder(c echo.Context) error {
	var input struct{ Path string }
	if err := decode(c, &input, 4096); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.service.Vault.CreateFolder(input.Path); err != nil {
		return err
	}
	return c.JSON(201, echo.Map{"path": input.Path})
}
func (a *API) move(c echo.Context) error {
	var input struct{ From, To, Base string }
	if err := decode(c, &input, 8192); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	note, err := a.service.Vault.Move(input.From, input.To, input.Base)
	if err != nil {
		return err
	}
	if err := a.service.Index.Update(a.service.Vault, input.From, input.To); err != nil {
		return err
	}
	return c.JSON(200, note)
}

var wiki = regexp.MustCompile("\\[\\[([^\\]\\n]+)\\]\\]")

func (a *API) links(c echo.Context) error {
	name := c.QueryParam("path")
	if err := storage.ValidateNotePath(name); err != nil {
		return err
	}
	notes, err := a.service.Vault.Notes()
	if err != nil {
		return err
	}
	result := []string{}
	for _, n := range notes {
		for _, match := range wiki.FindAllStringSubmatch(n.Content, -1) {
			target := strings.TrimSuffix(strings.TrimSpace(match[1]), ".md") + ".md"
			if target == name || target == path.Base(name) {
				result = append(result, n.Path)
				break
			}
		}
	}
	return c.JSON(200, result)
}
