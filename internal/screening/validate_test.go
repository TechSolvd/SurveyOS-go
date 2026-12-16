package screening

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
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
		{"概要.PnG", p, "image/png"}, {"photo 1.jpg", j, "image/jpeg"}, {"photo.JPEG", j, "image/jpeg"},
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
