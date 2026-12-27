package middleware

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestGzip(t *testing.T) {
	long := strings.Repeat("abcdefgh", 500)
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Header("Vary", "Origin") }, Gzip()) // as the CORS middleware does
	r.GET("/long", func(c *gin.Context) { c.JSON(http.StatusTeapot, long) })
	r.GET("/short", func(c *gin.Context) { c.JSON(http.StatusOK, "short") })
	r.GET("/image", func(c *gin.Context) { c.Data(http.StatusOK, "image/jpeg", []byte(long)) })
	r.GET("/empty", func(c *gin.Context) { c.Status(http.StatusNoContent) })

	for _, tc := range []struct {
		path, accept string
		status       int
		compressed   bool
		body         string
	}{
		{"/long", "gzip, deflate, br", http.StatusTeapot, true, `"` + long + `"`},
		{"/long", "", http.StatusTeapot, false, `"` + long + `"`},
		{"/short", "gzip", http.StatusOK, false, `"short"`},
		{"/image", "gzip", http.StatusOK, false, long},
		{"/empty", "gzip", http.StatusNoContent, false, ""},
	} {
		t.Run(tc.path+" "+tc.accept, func(t *testing.T) {
			// Twice: the second response reuses the pooled writer of the first.
			for range 2 {
				req := httptest.NewRequest(http.MethodGet, tc.path, nil)
				req.Header.Set("Accept-Encoding", tc.accept)
				w := httptest.NewRecorder()
				r.ServeHTTP(w, req)

				if w.Code != tc.status {
					t.Fatalf("status %d, want %d", w.Code, tc.status)
				}
				if vary := strings.Join(w.Header().Values("Vary"), ","); vary != "Origin,Accept-Encoding" {
					t.Fatalf("Vary = %q", vary)
				}
				if got := w.Header().Get("Content-Encoding") == "gzip"; got != tc.compressed {
					t.Fatalf("compressed = %v, want %v", got, tc.compressed)
				}
				var body io.Reader = w.Body
				if tc.compressed {
					if w.Body.Len() >= len(tc.body)/2 {
						t.Fatalf("%d of %d bytes left", w.Body.Len(), len(tc.body))
					}
					gz, err := gzip.NewReader(w.Body)
					if err != nil {
						t.Fatal(err)
					}
					body = gz
				}
				if data, err := io.ReadAll(body); err != nil || string(data) != tc.body {
					t.Fatalf("body of %d bytes, %v; want %d bytes", len(data), err, len(tc.body))
				}
			}
		})
	}
}
