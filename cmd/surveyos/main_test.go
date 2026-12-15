package main

import (
	"context"
	"net/http/httptest"
	"testing"
)

func TestMissingConfiguration(t *testing.T) {
	t.Setenv("SURVEYOS_DATABASE_URL", "")
	if err := run(t.Context()); err == nil || err.Error() != "missing employee service configuration" {
		t.Fatal("server must fail closed without configuration")
	}
}

func TestProbes(t *testing.T) {
	available := false
	h := probes(func(ctx context.Context) bool {
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("unbounded readiness check")
		}
		return available
	})
	for _, test := range []struct {
		path   string
		up     bool
		status int
	}{
		{"/live", false, 204}, {"/ready", false, 503}, {"/ready", true, 204}, {"/", true, 404},
	} {
		available = test.up
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", test.path, nil))
		if w.Code != test.status || w.Body.Len() != 0 && test.status != 404 {
			t.Fatal(test, w.Code)
		}
	}
}
