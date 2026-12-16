package screening

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func formats(t *testing.T) ([]byte, []byte) {
	t.Helper()
	var p, j bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 3))
	if err := png.Encode(&p, img); err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(&j, img, nil); err != nil {
		t.Fatal(err)
	}
	return p.Bytes(), j.Bytes()
}

// A self-contained blank page with correct offsets for each synthetic variant.
func pdf(extra string) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	var offsets []int
	for i, obj := range []string{
		"/Type /Catalog /Pages 2 0 R " + extra,
		"/Type /Pages /Kids [3 0 R] /Count 1",
		"/Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << >>",
	} {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n<< %s >>\nendobj\n", i+1, obj)
	}
	xref := b.Len()
	b.WriteString("xref\n0 4\n0000000000 65535 f \n")
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Root 1 0 R /Size 4 >>\nstartxref\n%d\n%%%%EOF\n", xref)
	return b.Bytes()
}

func TestValidate(t *testing.T) {
	t.Setenv("SURVEYOS_UPLOAD_MAX_BYTES", "")
	p, j := formats(t)
	doc := pdf("")
	for _, tc := range []struct {
		name string
		data []byte
		mime string
	}{
		{"map\u202fscan.png", p, "image/png"}, {"概要.PnG", p, "image/png"}, {"photo 1.jpg", j, "image/jpeg"}, {"photo.JPEG", j, "image/jpeg"},
		{"plan.pdf", doc, "application/pdf"}, {"fake.pdf", p, ""}, {"fake.png", j, ""}, {"fake.jpeg", doc, ""},
		{"empty.png", nil, ""}, {"bad.png", p[:len(p)-1], ""}, {"bad.jpg", j[:len(j)-2], ""},
		{"bad.pdf", []byte("%PDF-1.5\nrandom\n%%EOF"), ""},
		{"active.pdf", pdf("/OpenAction << /S /Java#53cript /JS (alert) >>"), ""},
		{"archive.pdf", pdf("/Comment (PK\003\004)"), ""},
		{"extra.png", append(bytes.Clone(p), 'x'), ""},
		{"extra.jpg", append(bytes.Clone(j), 'x', 0xff, 0xd9), ""},
		{"extra.pdf", append(bytes.Clone(doc), 'x'), ""},
		{"trailing.pdf", append(bytes.Clone(doc), []byte("MZ...%%EOF")...), ""},
		{"exec.jpg", []byte("MZ"), ""}, {"virus.zip", p, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Validate(tc.name, tc.data)
			if got != tc.mime || (err == nil) != (tc.mime != "") {
				t.Fatalf("got %q %v, want %q", got, err, tc.mime)
			}
		})
	}
}

func TestUnsafeFilename(t *testing.T) {
	p, _ := formats(t)
	for _, name := range []string{"", ".png", "../x.png", "dir\\x.png", "C:x.png", "tab\t.png", "x\r\ny.png", "\u202etxt.png", "\xff.png", "x.png ", strings.Repeat("x", 252) + ".png"} {
		if _, err := Validate(name, p); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
}

func TestLimits(t *testing.T) {
	p, _ := formats(t)
	t.Setenv("SURVEYOS_UPLOAD_MAX_BYTES", "")
	if Limit() != 25<<20 {
		t.Fatal("default upload limit changed")
	}
	t.Setenv("SURVEYOS_UPLOAD_MAX_BYTES", fmt.Sprint(len(p)))
	if _, err := Validate("file.png", p); err != nil {
		t.Fatal(err)
	}
	for _, limit := range []string{fmt.Sprint(len(p) - 1), "-1", "0", "bad", "26214401"} {
		t.Setenv("SURVEYOS_UPLOAD_MAX_BYTES", limit)
		if _, err := Validate("file.png", p); err == nil {
			t.Errorf("accepted with limit %q", limit)
		}
	}
}

// Place private ancillary data before IEND with a valid length and CRC.
// Appending padding after IEND would test trailing-data rejection instead.
func withPNGChunk(p, payload []byte) []byte {
	end := len(p) - 12
	out := make([]byte, 0, len(p)+len(payload)+12)
	out = append(out, p[:end]...)
	out = binary.BigEndian.AppendUint32(out, uint32(len(payload)))
	out = append(out, "prIV"...)
	out = append(out, payload...)
	out = binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(out[end+4:]))
	return append(out, p[end:]...)
}

func TestDefaultSizeBoundary(t *testing.T) {
	t.Setenv("SURVEYOS_UPLOAD_MAX_BYTES", "")
	p, _ := formats(t)
	const limit = 25 << 20
	for _, size := range []int{limit, limit + 1} {
		data := withPNGChunk(p, make([]byte, size-len(p)-12))
		require.Len(t, data, size)
		_, err := png.Decode(bytes.NewReader(data))
		require.NoError(t, err)
		mime, err := Validate("survey.png", data)
		if size == limit {
			require.NoError(t, err)
			require.Equal(t, "image/png", mime)
		} else {
			require.ErrorIs(t, err, errInvalid)
			require.Empty(t, mime)
		}
	}
}

func TestZIPSignaturesInImages(t *testing.T) {
	t.Setenv("SURVEYOS_UPLOAD_MAX_BYTES", "")
	for _, marker := range []string{"PK\x03\x04", "PK\x05\x06"} {
		// Stored DEFLATE blocks preserve the four image pixels verbatim.
		img := image.NewGray(image.Rect(0, 0, 4, 1))
		copy(img.Pix, marker)
		var buf bytes.Buffer
		encoder := png.Encoder{CompressionLevel: png.NoCompression}
		require.NoError(t, encoder.Encode(&buf, img))
		require.True(t, bytes.Contains(buf.Bytes(), []byte(marker)))
		mime, err := Validate("survey.png", buf.Bytes())
		require.NoError(t, err)
		require.Equal(t, "image/png", mime)
	}

	p, _ := formats(t)
	for _, empty := range []bool{false, true} {
		var archive bytes.Buffer
		writer := zip.NewWriter(&archive)
		if !empty {
			_, err := writer.Create("file")
			require.NoError(t, err)
		}
		require.NoError(t, writer.Close())
		data := withPNGChunk(p, archive.Bytes())
		_, err := png.Decode(bytes.NewReader(data))
		require.NoError(t, err)
		_, err = zip.NewReader(bytes.NewReader(data), int64(len(data)))
		require.NoError(t, err)
		_, err = Validate("survey.png", data)
		require.ErrorIs(t, err, errInvalid)
	}
}
