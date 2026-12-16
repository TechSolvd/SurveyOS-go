package screening

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"
)

var (
	ErrInfected    = errors.New("document rejected by scanner")
	ErrUnavailable = errors.New("scanner verdict unavailable")
)

// Scan sends only the quarantined bytes to a dedicated clamd Unix socket.
// One request per connection makes a complete, unambiguous reply mandatory.
func Scan(ctx context.Context, data []byte) error {
	socket := os.Getenv("SURVEYOS_CLAMD_SOCKET")
	if !filepath.IsAbs(socket) || len(data) == 0 || int64(len(data)) > Limit() {
		return ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
	if err != nil {
		return ErrUnavailable
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	if err := sendStream(conn, data); err != nil {
		return ErrUnavailable
	}
	reply, err := io.ReadAll(io.LimitReader(conn, 4096))
	if err != nil || len(reply) >= 4096 || ctx.Err() != nil {
		return ErrUnavailable
	}
	if string(reply) == "stream: OK\x00" {
		return nil
	}
	if bytes.HasPrefix(reply, []byte("stream: ")) && bytes.HasSuffix(reply, []byte(" FOUND\x00")) &&
		bytes.Count(reply, []byte{0}) == 1 {
		return ErrInfected
	}
	return ErrUnavailable
}

func sendStream(w io.Writer, data []byte) error {
	if _, err := io.WriteString(w, "zINSTREAM\x00"); err != nil {
		return err
	}
	for len(data) > 0 {
		n := min(len(data), 64<<10)
		if err := binary.Write(w, binary.BigEndian, uint32(n)); err != nil {
			return err
		}
		if _, err := w.Write(data[:n]); err != nil {
			return err
		}
		data = data[n:]
	}
	return binary.Write(w, binary.BigEndian, uint32(0))
}
