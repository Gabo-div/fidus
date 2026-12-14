package media

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime/debug"
	"runtime/metrics"
	"strings"
	"time"

	"github.com/ledongthuc/pdf"
)

// PDFCommand is the hidden subcommand of the server binary that parses one PDF from stdin. The parser can loop
// forever or overflow its stack on a crafted file, so it never runs inside the server.
const PDFCommand = "extract-pdf"

const (
	PDFTimeout     = 20 * time.Second
	maxPDFOutput   = MaxText * 8
	pdfSoftMemory  = 256 << 20
	pdfHardMemory  = 512 << 20
	pdfMaxStack    = 64 << 20
	memoryInterval = 20 * time.Millisecond
)

var childEnv = []string{"GOMEMLIMIT=256MiB", "GOMAXPROCS=1"}

type PDFParser interface {
	Parse(ctx context.Context, data []byte) (string, error)
}

// Child runs a PDF parser as a separate process with no environment, killed after Timeout, and keeps at most
// maxPDFOutput bytes of what it prints.
type Child struct {
	Path    string
	Args    []string
	Timeout time.Duration
}

// Self re-executes the running binary with PDFCommand.
func Self() Child {
	exe, _ := os.Executable()
	return Child{Path: exe, Args: []string{PDFCommand}, Timeout: PDFTimeout}
}

func (c Child) Parse(ctx context.Context, data []byte) (string, error) {
	if c.Path == "" {
		return "", errors.New("no PDF parser")
	}
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.Path, c.Args...) //nolint:gosec // the path is this binary or a test's
	cmd.Env = childEnv
	cmd.Stdin = bytes.NewReader(data)
	out := &capped{max: maxPDFOutput}
	cmd.Stdout = out
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return out.b.String(), nil
}

type capped struct {
	b   bytes.Buffer
	max int
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - c.b.Len(); room > 0 {
		c.b.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// ServePDF is the child's side: it reads one PDF from in, writes its text to out and returns the exit code.
func ServePDF(in io.Reader, out io.Writer) int {
	debug.SetMaxStack(pdfMaxStack)
	debug.SetMemoryLimit(pdfSoftMemory)
	go watchMemory()
	data, err := io.ReadAll(io.LimitReader(in, MaxDocumentBytes+1))
	if err != nil || len(data) > MaxDocumentBytes {
		return 1
	}
	text, err := pdfText(data)
	if err != nil {
		return 1
	}
	if len(text) > maxPDFOutput {
		text = text[:maxPDFOutput]
	}
	if _, err := io.WriteString(out, text); err != nil {
		return 1
	}
	return 0
}

func watchMemory() {
	sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	for range time.Tick(memoryInterval) {
		metrics.Read(sample)
		if sample[0].Value.Kind() == metrics.KindUint64 && sample[0].Value.Uint64() > pdfHardMemory {
			os.Exit(3)
		}
	}
}

func pdfText(data []byte) (text string, err error) {
	// The PDF parser panics on some malformed files.
	defer func() {
		if recover() != nil {
			text, err = "", errors.New("unreadable PDF")
		}
	}()
	r, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for i := 1; i <= min(r.NumPage(), maxPages) && b.Len() < MaxText*4; i++ {
		page := r.Page(i)
		if page.V.IsNull() {
			continue
		}
		t, err := page.GetPlainText(nil)
		if err != nil {
			continue
		}
		b.WriteString(t)
		b.WriteString("\n")
	}
	return b.String(), nil
}
