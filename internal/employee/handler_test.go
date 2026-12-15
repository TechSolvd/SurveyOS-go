package employee

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestEmployeeRoutes(t *testing.T) {
	dist := fstest.MapFS{"index.html": {Data: []byte("employee")}, "assets/app-123.js": {Data: []byte("js")}, "private": {Data: []byte("excluded")}}
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) })
	h, err := routes(api, dist)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		path        string
		code        int
		body, cache string
	}{
		{"/", 200, "employee", "no-cache"}, {"/assets/app-123.js", 200, "js", "immutable"},
		{"/assets/", 404, "404 page not found\n", "no-cache"}, {"/private", 401, "", ""}, {"/api/v1/me", 401, "", ""}, {"/auth/login", 401, "", ""},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", c.path, nil))
		if w.Code != c.code || w.Body.String() != c.body || !strings.Contains(w.Header().Get("Cache-Control"), c.cache) {
			t.Errorf("%s: %d %q %v", c.path, w.Code, w.Body.String(), w.Header())
		}
		if c.path == "/" && w.Header().Get("Referrer-Policy") != "same-origin" {
			t.Error("document policy must preserve Origin for same-origin writes")
		}
		if c.code == 200 && !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Error("missing CSP")
		}
	}
	if _, err := New(t.Context(), Config{}, nil, dist); err == nil {
		t.Fatal("accepted missing database")
	}
}
