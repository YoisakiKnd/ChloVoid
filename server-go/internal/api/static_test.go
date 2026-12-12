package api

import (
	"bytes"
	"compress/gzip"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/labstack/echo/v4"
)

func TestStaticNegotiation(t *testing.T) {
	var packed bytes.Buffer
	w := gzip.NewWriter(&packed)
	w.Write([]byte("let value=1"))
	w.Close()
	e := echo.New()
	e.GET("/_app/*", staticAssets(fstest.MapFS{"_app/immutable/main.js.gz": {Data: packed.Bytes()}}))
	for _, encoding := range []string{"gzip", "br, gzip", "gzip;q=0", "identity", ""} {
		req := httptest.NewRequest("GET", "/_app/immutable/main.js", nil)
		req.Header.Set("Accept-Encoding", encoding)
		r := httptest.NewRecorder()
		e.ServeHTTP(r, req)
		expected := "let value=1"
		if encoding == "gzip" || encoding == "br, gzip" {
			expected = packed.String()
		}
		if r.Code != 200 || r.Header().Get("Vary") != "Accept-Encoding" || r.Body.String() != expected {
			t.Fatal(encoding, r)
		}
	}
}
