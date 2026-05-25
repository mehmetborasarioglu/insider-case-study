package httpx

import "net/http"

// noCacheUI stops browsers reusing a cached UI asset. embed.FS reports
// a zero ModTime, so conditional revalidation would always 304 and
// serve stale files forever. no-store avoids that, and we strip
// Last-Modified before the body is written so the file server's zero
// value can't leak through and re-enable revalidation.
func noCacheUI(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Expires", "0")
		next.ServeHTTP(stripLastModified{w}, r)
	})
}

// stripLastModified drops Last-Modified (and ETag) just before the
// header is written, so http.FileServer's value from the embedded
// file's zero modtime never reaches the client.
type stripLastModified struct{ http.ResponseWriter }

func (s stripLastModified) WriteHeader(code int) {
	s.ResponseWriter.Header().Del("Last-Modified")
	s.ResponseWriter.Header().Del("ETag")
	s.ResponseWriter.WriteHeader(code)
}
