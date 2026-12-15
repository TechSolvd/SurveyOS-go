package httpapi

import (
	"bufio"
	"crypto/sha256"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"golang.org/x/time/rate"
)

func TestCallerIsolation(t *testing.T) {
	for _, path := range []string{"/auth/login", "/api/v1/me"} {
		h, f := setup(t, true)
		h.requests = rate.NewLimiter(0, 200)
		for i := 0; i < 300; i++ {
			r := httptest.NewRequest("GET", origin+path, nil)
			r.RemoteAddr = fmt.Sprintf("192.0.2.1:%d", 10000+i)
			r.Header.Set("X-Forwarded-For", fmt.Sprintf("192.0.2.%d", i%250))
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if i == 299 && w.Code != 429 {
				t.Error("caller not throttled")
			}
		}
		raw := randomToken()
		f.sessions[sha256.Sum256([]byte(raw))] = true
		r := httptest.NewRequest("GET", origin+"/api/v1/me", nil)
		r.RemoteAddr = "192.0.2.2:1234"
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: raw})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Errorf("anonymous %s exhausted employee capacity: %d", path, w.Code)
		}
	}
}

func TestRejectNonASCIIOrigin(t *testing.T) {
	h, f := setup(t, true)
	if _, err := New("https://bücher.example", h.provider, f, f, f, f); err == nil {
		t.Error("expected an ASCII origin")
	}
}

func TestIncompleteChunkedUpload(t *testing.T) {
	h, f := setup(t, true)
	f.Principal.Grants = []access.Grant{{OfficeID: office, Role: "administrator", Permission: "grants.manage"}}
	raw := randomToken()
	f.sessions[sha256.Sum256([]byte(raw))] = true
	srv := httptest.NewServer(h)
	defer srv.Close()
	conn, err := net.DialTimeout("tcp", srv.Listener.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err = conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	// Deliberately withhold the terminating chunk. The client should receive
	// a 413 and a connection close without waiting for the rest of the upload.
	_, err = fmt.Fprintf(conn, "PUT /api/v1/offices/%s/members/%s/roles HTTP/1.1\r\nHost: office.example.invalid\r\nOrigin: %s\r\nCookie: %s=%s\r\nX-CSRF-Token: %s\r\nIdempotency-Key: %s\r\nIf-Match: \"1\"\r\nContent-Type: application/json\r\nTransfer-Encoding: chunked\r\n\r\n1001\r\n%s\r\n", office, office, origin, sessionCookie, raw, csrf(raw), office, strings.Repeat("x", 4097))
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 413 || !res.Close {
		t.Fatalf("status %d close %v", res.StatusCode, res.Close)
	}
}
