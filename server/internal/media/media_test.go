package media

import (
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

type describer struct {
	text string
	err  error
	got  []byte
}

func (d *describer) Describe(_ context.Context, image []byte, _ string) (string, error) {
	d.got = image
	return d.text, d.err
}

type transcriber struct{ text string }

func (t transcriber) Transcribe(context.Context, []byte, string) (string, error) { return t.text, nil }

func TestImagesAreDescribedByTheSourcesAgent(t *testing.T) {
	d := &describer{text: "Flyer: exam Friday 9:00"}
	r := Reader{}
	got := r.Text(context.Background(), d, File{Kind: Image, MIME: "image/jpeg", Data: []byte("jpg")})
	if got != "[image: Flyer: exam Friday 9:00]" || string(d.got) != "jpg" {
		t.Fatalf("%q", got)
	}
	if got := r.Text(context.Background(), nil, File{Kind: Image, MIME: "image/jpeg", Data: []byte("jpg")}); got != "[image not read]" {
		t.Fatalf("an agent without vision: %q", got)
	}
	d.err = errors.New("no vision")
	if got := r.Text(context.Background(), d, File{Kind: Image, MIME: "image/jpeg", Data: []byte("jpg")}); got != "[image not read]" {
		t.Fatalf("a failed description: %q", got)
	}
}

func TestVoiceNotesNeedATranscriber(t *testing.T) {
	voice := File{Kind: Voice, MIME: "audio/ogg", Data: []byte("ogg")}
	if got := (Reader{}).Text(context.Background(), nil, voice); got != "[voice note not transcribed]" {
		t.Fatalf("%q", got)
	}
	r := Reader{Transcriber: transcriber{text: " llego a las 5 "}}
	if got := r.Text(context.Background(), nil, voice); got != "[voice note transcript: llego a las 5]" {
		t.Fatalf("%q", got)
	}
}

func TestDocumentsThatAreNotPDFOrUnreadableAreMarked(t *testing.T) {
	r := Reader{}
	if got := r.Text(context.Background(), nil, File{Kind: Document, MIME: "application/zip", Name: "x.zip", Data: []byte("zip")}); got != "[document x.zip not read]" {
		t.Fatalf("%q", got)
	}
	if got := r.Text(context.Background(), nil, File{Kind: Document, MIME: "application/pdf", Name: "broken.pdf", Data: []byte("not a pdf")}); got != "[document broken.pdf not read]" {
		t.Fatalf("%q", got)
	}
}

func TestLongTextIsClipped(t *testing.T) {
	r := Reader{Transcriber: transcriber{text: strings.Repeat("a", 10000)}}
	got := r.Text(context.Background(), nil, File{Kind: Voice, MIME: "audio/ogg", Data: []byte("x")})
	if len([]rune(got)) > MaxText+40 {
		t.Fatalf("length %d", len([]rune(got)))
	}
}

func TestWhisperPostsTheAudioToTheInferenceEndpoint(t *testing.T) {
	var fields map[string]string
	var audio string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/inference" {
			t.Errorf("path %s", r.URL.Path)
		}
		_, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		mr := multipart.NewReader(r.Body, params["boundary"])
		fields = map[string]string{}
		for {
			p, err := mr.NextPart()
			if err != nil {
				break
			}
			b, _ := io.ReadAll(p)
			if p.FormName() == "file" {
				audio = string(b)
			} else {
				fields[p.FormName()] = string(b)
			}
		}
		w.Write([]byte(`{"text":" hola, llego tarde\n"}`))
	}))
	defer srv.Close()
	text, err := Whisper{URL: srv.URL, HTTP: srv.Client()}.Transcribe(context.Background(), []byte("ogg-bytes"), "audio/ogg")
	if err != nil || text != "hola, llego tarde" {
		t.Fatalf("%q %v", text, err)
	}
	if audio != "ogg-bytes" || fields["response_format"] != "json" {
		t.Fatalf("audio %q fields %v", audio, fields)
	}
}

func TestWhisperErrorsAreErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer srv.Close()
	if _, err := (Whisper{URL: srv.URL, HTTP: srv.Client()}).Transcribe(context.Background(), []byte("x"), "audio/ogg"); err == nil {
		t.Fatal("expected an error")
	}
}

// onePagePDF builds a minimal valid PDF whose only page shows text.
func onePagePDF(text string) []byte {
	stream := "BT /F1 12 Tf 72 720 Td (" + text + ") Tj ET"
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		"<< /Length " + itoa(len(stream)) + " >>\nstream\n" + stream + "\nendstream",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	var b strings.Builder
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects))
	for i, o := range objects {
		offsets[i] = b.Len()
		b.WriteString(itoa(i+1) + " 0 obj\n" + o + "\nendobj\n")
	}
	xref := b.Len()
	b.WriteString("xref\n0 " + itoa(len(objects)+1) + "\n0000000000 65535 f \n")
	for _, off := range offsets {
		s := itoa(off)
		b.WriteString(strings.Repeat("0", 10-len(s)) + s + " 00000 n \n")
	}
	b.WriteString("trailer\n<< /Size " + itoa(len(objects)+1) + " /Root 1 0 R >>\nstartxref\n" + itoa(xref) + "\n%%EOF\n")
	return []byte(b.String())
}

func itoa(n int) string { return strconv.Itoa(n) }

func TestPDFTextIsExtracted(t *testing.T) {
	got := (Reader{}).Text(context.Background(), nil, File{Kind: Document, MIME: "application/pdf", Name: "syllabus.pdf", Data: onePagePDF("Final exam on December 20")})
	if !strings.HasPrefix(got, "[document syllabus.pdf: ") || !strings.Contains(got, "Final exam on December 20") {
		t.Fatalf("%q", got)
	}
}
