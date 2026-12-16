package screening

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"regexp"
	"time"
)

var pdfTrailer = regexp.MustCompile(`^startxref[ \t\r\n]+[0-9]+[ \t\r\n]+%%EOF[ \t\r\n]*$`)

// qpdf needs seekable input. Unlink the private temporary file before writing
// any bytes and pass the descriptor to both bounded, non-interactive checks.
func validPDF(data []byte) bool {
	// qpdf permits trailing bytes. Require an intact final cross-reference footer.
	last := bytes.LastIndex(data, []byte("startxref"))
	if !bytes.HasPrefix(data, []byte("%PDF-")) || last < 0 || !pdfTrailer.Match(data[last:]) {
		return false
	}
	f, err := os.CreateTemp("", "surveyos-pdf-*")
	if err != nil {
		return false
	}
	defer f.Close()
	if os.Remove(f.Name()) != nil {
		return false
	}
	if _, err := f.Write(data); err != nil {
		return false
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	qpdf := func(flags ...string) *exec.Cmd {
		args := []string{"--as=268435456", "--cpu=4", "--core=0", "--", "qpdf", "/proc/self/fd/3"}
		cmd := exec.CommandContext(ctx, "/usr/bin/prlimit", append(args, flags...)...)
		cmd.Env = []string{"PATH=/usr/bin:/bin"}
		cmd.ExtraFiles = []*os.File{f}
		return cmd
	}
	if qpdf("--check").Run() != nil {
		return false
	}
	// Parse canonical names, including escaped names and compressed objects.
	cmd := qpdf("--json", "--json-key=qpdf", "--json-key=pages")
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return false
	}
	const maxMetadata = 8 << 20
	meta, err := io.ReadAll(io.LimitReader(out, maxMetadata+1))
	if err != nil || len(meta) > maxMetadata {
		cancel()
	}
	return cmd.Wait() == nil && err == nil && len(meta) <= maxMetadata && passivePDF(meta)
}

func passivePDF(meta []byte) bool {
	var info struct{ Pages []json.RawMessage }
	if json.Unmarshal(meta, &info) != nil || len(info.Pages) == 0 {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(meta))
	for {
		token, err := d.Token()
		if err != nil {
			return err == io.EOF
		}
		switch token {
		case "/Encrypt", "/JavaScript", "/JS", "/Launch", "/EmbeddedFiles", "/EmbeddedFile",
			"/EF", "/RichMedia", "/XFA", "/SubmitForm", "/ImportData", "/GoToE", "/GoToR":
			return false
		}
	}
}
