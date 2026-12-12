package api

import (
	"compress/gzip"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/labstack/echo/v4"
)

func acceptsGzip(value string) bool {
	for _, part := range strings.Split(value, ",") {
		coding, param, has := strings.Cut(part, ";")
		if !strings.EqualFold(strings.TrimSpace(coding), "gzip") {
			continue
		}
		if !has {
			return true
		}
		key, v, _ := strings.Cut(strings.TrimSpace(param), "=")
		q, err := strconv.ParseFloat(v, 64)
		return key == "q" && err == nil && q > 0 && q <= 1
	}
	return false
}

// Embedded JS and CSS exist only once. Stream identity for non-gzip clients.
func staticAssets(web fs.FS) echo.HandlerFunc {
	plain := echo.WrapHandler(http.FileServer(http.FS(web)))
	return func(c echo.Context) error {
		name := strings.TrimPrefix(c.Request().URL.Path, "/")
		if !fs.ValidPath(name) || !strings.HasPrefix(name, "_app/") || strings.HasSuffix(name, ".gz") {
			return echo.ErrNotFound
		}
		header := c.Response().Header()
		kind := map[string]string{".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8", ".woff2": "font/woff2"}[path.Ext(name)]
		if kind != "" {
			header.Set("Content-Type", kind)
		}
		if strings.HasPrefix(name, "_app/immutable/") {
			header.Set("Cache-Control", "public,max-age=31536000,immutable")
		}
		if path.Ext(name) != ".js" && path.Ext(name) != ".css" {
			return plain(c)
		}
		f, err := web.Open(name + ".gz")
		if err != nil {
			if _, e := fs.Stat(web, name); e != nil {
				header.Del("Cache-Control")
				return echo.ErrNotFound
			}
			return plain(c)
		}
		defer f.Close()
		header.Add("Vary", "Accept-Encoding")
		if acceptsGzip(c.Request().Header.Get("Accept-Encoding")) {
			header.Set("Content-Encoding", "gzip")
			if st, err := f.Stat(); err == nil {
				header.Set("Content-Length", strconv.FormatInt(st.Size(), 10))
			}
			_, err = io.Copy(c.Response(), f)
			return err
		}
		stream, err := gzip.NewReader(f)
		if err != nil {
			return err
		}
		defer stream.Close()
		_, err = io.Copy(c.Response(), stream)
		return err
	}
}
