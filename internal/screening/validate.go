// Package screening verifies private upload formats and communicates with an
// isolated ClamAV service. No file contents or scanner output enter errors.
package screening

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

var errInvalid = errors.New("invalid document")

// Limit returns the file byte ceiling. Invalid deployment settings close intake.
func Limit() int64 {
	const ceiling = 25 << 20
	raw := os.Getenv("SURVEYOS_UPLOAD_MAX_BYTES")
	if raw == "" {
		return ceiling
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 1 || n > ceiling {
		return 0
	}
	return n
}

// Validate accepts a display name and complete bounded bytes. A valid format
// still requires an independent clean malware verdict before release.
func Validate(name string, data []byte) (string, error) {
	if len(data) == 0 || int64(len(data)) > Limit() || !validName(name) || archive(data) {
		return "", errInvalid
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".pdf":
		if validPDF(data) {
			return "application/pdf", nil
		}
	case ".jpg", ".jpeg":
		if validImage(data, true) {
			return "image/jpeg", nil
		}
	case ".png":
		if validImage(data, false) {
			return "image/png", nil
		}
	}
	return "", errInvalid
}

func validName(s string) bool {
	return len(s) <= 255 && len(s) > len(path.Ext(s)) && utf8.ValidString(s) &&
		strings.TrimSpace(s) == s && !strings.ContainsAny(s, "/\\:") &&
		strings.IndexFunc(s, func(r rune) bool { return !unicode.IsPrint(r) && !unicode.Is(unicode.Zs, r) }) == -1
}

// Block embedded archive signatures too, including self-extracting ZIP forms.
func archive(data []byte) bool {
	// A four-byte ZIP marker alone occurs in legitimate compressed pixels.
	// Look for corroborating records, including the empty ZIP directory.
	// Keep the stricter marker rule for PDFs, which support attachments.
	local := bytes.Contains(data, []byte("PK\x03\x04"))
	end := bytes.Contains(data, []byte("PK\x05\x06"))
	if local || end {
		if bytes.HasPrefix(data, []byte("%PDF-")) || (local && end) ||
			bytes.Contains(data, []byte("PK\x01\x02")) ||
			bytes.Contains(data, []byte("PK\x05\x06\x00\x00\x00\x00\x00\x00\x00\x00")) {
			return true
		}
	}
	for _, magic := range []string{"7z\xbc\xaf\x27\x1c", "Rar!\x1a\x07"} {
		if bytes.Contains(data, []byte(magic)) {
			return true
		}
	}
	return len(data) >= 262 && string(data[257:262]) == "ustar"
}

// Cap the decoded image budget independently of compressed upload size.
func validImage(data []byte, isJPEG bool) bool {
	if bytes.Contains(data, []byte("%PDF-")) {
		return false
	}
	r := bytes.NewReader(data)
	config := png.DecodeConfig
	if isJPEG {
		config = jpeg.DecodeConfig
	}
	c, err := config(r)
	if err != nil || c.Width <= 0 || c.Height <= 0 || c.Width > 16_000_000/c.Height {
		return false
	}
	r.Reset(data)
	var img image.Image
	if isJPEG {
		img, err = jpeg.Decode(jpegReader{r})
	} else {
		img, err = png.Decode(r)
	}
	return err == nil && r.Len() == 0 && img.Bounds().Size() == image.Pt(c.Width, c.Height)
}

// The JPEG decoder buffers ahead. Stop each read at a possible EOI marker
// so appended data cannot disappear into that buffer, even with EXIF previews.
type jpegReader struct{ *bytes.Reader }

func (r jpegReader) Read(buf []byte) (int, error) {
	n, err := r.Reader.Read(buf)
	if i := bytes.IndexByte(buf[:n], 0xd9); i >= 0 {
		_, err = r.Seek(int64(i+1-n), 1)
		return i + 1, err
	}
	return n, err
}
