package media

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strings"
	"testing"
	"time"
)

// The test binary stands in for the server binary: it answers PDFCommand like main does, plus a few
// misbehaving parsers.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case PDFCommand:
			os.Exit(ServePDF(os.Stdin, os.Stdout))
		case "transcribe":
			b, _ := io.ReadAll(os.Stdin)
			fmt.Printf(" heard %s\n", b)
			os.Exit(0)
		case "unreadable":
			fmt.Fprintln(os.Stderr, "no audio track")
			os.Exit(1)
		case "hang":
			select {}
		case "overflow":
			debug.SetMaxStack(pdfMaxStack)
			var recurse func(int) int
			recurse = func(n int) int { return recurse(n+1) + 1 }
			recurse(0)
		case "flood":
			for {
				if _, err := os.Stdout.WriteString(strings.Repeat("x", 1<<16)); err != nil {
					os.Exit(1)
				}
			}
		case "env":
			fmt.Print(strings.Join(os.Environ(), "\n"))
			os.Exit(0)
		}
	}
	os.Exit(m.Run())
}

func child(cmd string, timeout time.Duration) Child {
	return Child{Path: os.Args[0], Args: []string{cmd}, Timeout: timeout}
}

func pdfFile(data []byte) File {
	return File{Kind: Document, MIME: "application/pdf", Name: "x.pdf", Data: data}
}

func TestPDFsAreParsedOutsideTheServerProcess(t *testing.T) {
	r := Reader{PDF: Child{Path: "/nonexistent/assistant", Args: []string{PDFCommand}, Timeout: time.Second}}
	if got := r.Text(context.Background(), nil, pdfFile(onePagePDF("Final exam"))); got != "[document x.pdf not read]" {
		t.Fatalf("a PDF was parsed without the child: %q", got)
	}
	r = Reader{PDF: child(PDFCommand, 10*time.Second)}
	if got := r.Text(context.Background(), nil, pdfFile(onePagePDF("Final exam"))); got != "[document x.pdf: Final exam]" {
		t.Fatalf("%q", got)
	}
}

func TestAPDFParserThatHangsIsKilledAtTheTimeLimit(t *testing.T) {
	r := Reader{PDF: child("hang", 300*time.Millisecond)}
	start := time.Now()
	got := r.Text(context.Background(), nil, pdfFile(onePagePDF("x")))
	if got != "[document x.pdf not read]" {
		t.Fatalf("%q", got)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("took %s", took)
	}
}

func TestAPDFParserThatOverflowsItsStackOnlyLosesTheDocument(t *testing.T) {
	r := Reader{PDF: child("overflow", 20*time.Second)}
	if got := r.Text(context.Background(), nil, pdfFile(onePagePDF("x"))); got != "[document x.pdf not read]" {
		t.Fatalf("%q", got)
	}
}

func TestTheChildsOutputIsCapped(t *testing.T) {
	text, _ := child("flood", 2*time.Second).Parse(context.Background(), []byte("x"))
	if len(text) > maxPDFOutput {
		t.Fatalf("read %d bytes", len(text))
	}
}

func TestTheChildGetsNoneOfTheServersEnvironment(t *testing.T) {
	t.Setenv("ASSISTANT_SECRET_FOR_TEST", "s3cret")
	text, err := child("env", 10*time.Second).Parse(context.Background(), nil)
	if err != nil || strings.Contains(text, "s3cret") || !strings.Contains(text, "GOMEMLIMIT=") {
		t.Fatalf("%v %q", err, text)
	}
}

func TestServePDFWritesTheTextOfAPDF(t *testing.T) {
	var out bytes.Buffer
	if code := ServePDF(bytes.NewReader(onePagePDF("Final exam on December 20")), &out); code != 0 || !strings.Contains(out.String(), "Final exam on December 20") {
		t.Fatalf("%d %q", code, out.String())
	}
	out.Reset()
	if code := ServePDF(strings.NewReader("not a pdf"), &out); code == 0 {
		t.Fatalf("a broken PDF succeeded: %q", out.String())
	}
}
