//go:build browser

package employee

import (
	"net/http"
	"os"
	"testing"
	"time"
)

// Playwright starts and stops this loopback-only fixture. Serve the built
// workspace with the actual document headers. Inspect writes on the wire,
// after browser referrer policy processing, rather than at interception.
func TestBrowserServer(t *testing.T) {
	const address = "127.0.0.1:4173"
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != "http://"+address {
			t.Logf("unexpected %s origin %q", r.Method, r.Header.Get("Origin"))
			w.WriteHeader(403)
			return
		}
		switch r.Method {
		case "POST":
			w.WriteHeader(204)
		case "PUT":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"version":3}`))
		default:
			w.WriteHeader(404)
		}
	})
	h, err := routes(api, os.DirFS("../../web/dist"))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Addr: address, Handler: h, ReadHeaderTimeout: 5 * time.Second}
	t.Fatal(srv.ListenAndServe())
}
