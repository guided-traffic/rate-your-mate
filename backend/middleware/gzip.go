package middleware

import (
	"compress/gzip"
	"io"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
)

// gzipMinSize is the response size from which on compressing pays off; smaller
// ones fit into one packet anyway.
const gzipMinSize = 1024

var gzipWriters = sync.Pool{New: func() any { return gzip.NewWriter(io.Discard) }}

// Gzip compresses JSON responses for clients that accept it. The ingress passes
// API responses through as they are, and the games list is several hundred KB
// of very repetitive JSON.
func Gzip() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Writer.Header().Add("Vary", "Accept-Encoding")
		if !strings.Contains(c.GetHeader("Accept-Encoding"), "gzip") {
			c.Next()
			return
		}
		w := &gzipWriter{ResponseWriter: c.Writer}
		c.Writer = w
		defer w.finish()
		c.Next()
	}
}

// gzipWriter decides on the first write whether to compress: c.JSON sets the
// content type before and writes the whole body at once.
type gzipWriter struct {
	gin.ResponseWriter
	started bool
	gz      *gzip.Writer // nil if the response is passed through
}

func (w *gzipWriter) Write(data []byte) (int, error) {
	if !w.started {
		w.started = true
		h := w.Header()
		if len(data) >= gzipMinSize && h.Get("Content-Encoding") == "" && strings.HasPrefix(h.Get("Content-Type"), "application/json") {
			h.Set("Content-Encoding", "gzip")
			h.Del("Content-Length")
			w.gz = gzipWriters.Get().(*gzip.Writer)
			w.gz.Reset(w.ResponseWriter)
		}
	}
	if w.gz != nil {
		return w.gz.Write(data)
	}
	return w.ResponseWriter.Write(data)
}

func (w *gzipWriter) WriteString(s string) (int, error) {
	return w.Write([]byte(s))
}

func (w *gzipWriter) finish() {
	if w.gz != nil {
		_ = w.gz.Close()
		gzipWriters.Put(w.gz)
		w.gz = nil
	}
}
