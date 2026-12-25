package middleware

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

type etagResponseWriter struct {
	gin.ResponseWriter
	body   bytes.Buffer
	status int
}

func (w *etagResponseWriter) WriteHeader(code int) {
	w.status = code
}

func (w *etagResponseWriter) Write(b []byte) (int, error) {
	return w.body.Write(b)
}

func (w *etagResponseWriter) WriteString(s string) (int, error) {
	return w.body.WriteString(s)
}

func (w *etagResponseWriter) Flush() {
	// Buffered for ETag calculation; do not flush prematurely.
}

func matchETag(header, etag string) bool {
	if header == "" {
		return false
	}
	for _, part := range strings.Split(header, ",") {
		candidate := strings.TrimSpace(part)
		if candidate == "*" || candidate == etag || candidate == strings.TrimPrefix(etag, "W/") {
			return true
		}
	}
	return false
}

// ETag computes a weak SHA-256 ETag for 200 GET responses so polling endpoints
// can return 304 Not Modified with an empty body when payloads are unchanged.
func ETag() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Method != http.MethodGet {
			c.Next()
			return
		}
		orig := c.Writer
		buf := &etagResponseWriter{ResponseWriter: orig, status: http.StatusOK}
		c.Writer = buf

		c.Next()

		c.Writer = orig
		data := buf.body.Bytes()
		if buf.status == http.StatusOK && len(data) > 0 {
			sum := sha256.Sum256(data)
			etag := `W/"` + hex.EncodeToString(sum[:8]) + `"`
			orig.Header().Set("ETag", etag)
			if orig.Header().Get("Cache-Control") == "" {
				orig.Header().Set("Cache-Control", "no-cache")
			}
			if matchETag(c.GetHeader("If-None-Match"), etag) {
				orig.WriteHeader(http.StatusNotModified)
				return
			}
		}
		orig.WriteHeader(buf.status)
		if len(data) > 0 {
			_, _ = orig.Write(data)
		}
	}
}
