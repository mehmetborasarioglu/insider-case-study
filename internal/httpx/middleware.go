package httpx

import (
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5/middleware"
	"github.com/unrolled/secure"
)

// WithMiddleware wraps the handler with the standard middleware stack.
// Order matters. The outermost runs first on the way in and last on
// the way out:
//
//  1. Recoverer turns panics into 500s and logs the stack
//  2. RealIP rewrites RemoteAddr from trusted proxy headers
//  3. RequestID stamps every request with a UUID, surfaced as X Request Id
//  4. RequestLogger emits one structured slog line per request
//  5. secure.Handler sets HSTS, CSP, X Content Type Options and friends
func WithMiddleware(h http.Handler) http.Handler {
	sec := secure.New(secure.Options{
		FrameDeny:            true,
		ContentTypeNosniff:   true,
		BrowserXssFilter:     true,
		ReferrerPolicy:       "no-referrer",
		STSSeconds:           31536000,
		STSIncludeSubdomains: true,
		// CSP notes:
		//  * script-src is locked down to 'self' now that no inline
		//    script tags or handlers ship with the UI or docs page.
		//  * style-src keeps 'unsafe-inline' because Swagger UI's
		//    bundle injects <style> tags at runtime for its icons
		//    and theme; without that allowance the docs page breaks.
		ContentSecurityPolicy: "default-src 'self'; " +
			"img-src 'self' data:; " +
			"style-src 'self' 'unsafe-inline'; " +
			"script-src 'self'; " +
			"connect-src 'self'",
	})

	stack := sec.Handler(h)
	stack = middleware.RequestLogger(slogLogFormatter{})(stack)
	stack = middleware.RequestID(stack)
	stack = middleware.RealIP(stack)
	stack = middleware.Recoverer(stack)
	return stack
}

// slogLogFormatter routes chi's request logger into our slog logger so
// request and application logs share one JSON stream.
type slogLogFormatter struct{}

func (slogLogFormatter) NewLogEntry(r *http.Request) middleware.LogEntry {
	return &slogLogEntry{request: r, start: time.Now()}
}

type slogLogEntry struct {
	request *http.Request
	start   time.Time
}

func (e *slogLogEntry) Write(status, bytes int, _ http.Header, elapsed time.Duration, _ any) {
	slog.InfoContext(e.request.Context(), "request",
		"method", e.request.Method,
		"path", e.request.URL.Path,
		"status", status,
		"bytes", bytes,
		"duration_ms", elapsed.Milliseconds(),
		"request_id", middleware.GetReqID(e.request.Context()),
		"remote", e.request.RemoteAddr,
	)
}

func (e *slogLogEntry) Panic(v any, stack []byte) {
	slog.ErrorContext(e.request.Context(), "panic",
		"panic", fmt.Sprintf("%v", v),
		"stack", string(stack),
		"request_id", middleware.GetReqID(e.request.Context()),
	)
}
