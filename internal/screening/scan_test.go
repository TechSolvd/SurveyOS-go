package screening

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"path/filepath"
	"testing"
	"time"
)

// Exercise the wire protocol using only a test-local Unix socket.
func fakeScanner(t *testing.T, want []byte, reply string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "clamd")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SURVEYOS_CLAMD_SOCKET", path)
	done := make(chan struct{})
	t.Cleanup(func() { l.Close(); <-done })
	go func() {
		defer close(done)
		c, err := l.Accept()
		if err != nil {
			t.Error(err)
			return
		}
		defer c.Close()
		if err := c.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
			t.Error(err)
			return
		}
		header := make([]byte, 10)
		if _, err := io.ReadFull(c, header); err != nil || string(header) != "zINSTREAM\x00" {
			t.Errorf("bad command %q %v", header, err)
			return
		}
		var body bytes.Buffer
		for {
			var n uint32
			if err := binary.Read(c, binary.BigEndian, &n); err != nil {
				t.Error(err)
				return
			}
			if n == 0 {
				break
			}
			if _, err := io.CopyN(&body, c, int64(n)); err != nil {
				t.Error(err)
				return
			}
		}
		if !bytes.Equal(body.Bytes(), want) {
			t.Error("changed scanner payload")
		}
		if reply == "stall" {
			if _, err := c.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
				t.Errorf("client did not disconnect: %v", err)
			}
			return
		}
		if _, err := io.WriteString(c, reply); err != nil {
			t.Error(err)
		}
	}()
}

func TestScan(t *testing.T) {
	t.Setenv("SURVEYOS_UPLOAD_MAX_BYTES", "")
	data := bytes.Repeat([]byte("private\x00"), 20000)
	for _, tc := range []struct {
		name, reply string
		want        error
	}{
		{"clean", "stream: OK\x00", nil},
		{"infected", "stream: Eicar-Test-Signature FOUND\x00", ErrInfected},
		{"error", "stream: canary ERROR\x00", ErrUnavailable},
		{"truncated", "stream: OK", ErrUnavailable},
		{"extra", "stream: OK\x00stream: malware FOUND\x00", ErrUnavailable},
		{"timeout", "stall", ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeScanner(t, data, tc.reply)
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			if err := Scan(ctx, data); err != tc.want {
				t.Fatalf("got %v want %v", err, tc.want)
			}
		})
	}
}

func TestScannerUnavailable(t *testing.T) {
	for _, path := range []string{"", "relative", filepath.Join(t.TempDir(), "missing")} {
		t.Setenv("SURVEYOS_CLAMD_SOCKET", path)
		if err := Scan(t.Context(), []byte("a")); err != ErrUnavailable {
			t.Fatalf("got %v", err)
		}
	}
}
