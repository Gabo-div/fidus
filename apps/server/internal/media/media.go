// Package media turns pictures, voice notes and PDFs from the sources into text the agents can read.
// The text is as untrusted as the messages it came with.
package media

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ledongthuc/pdf"

	"github.com/Gabo-div/n8n-assistant/server/internal/agents"
)

type Kind string

const (
	Image    Kind = "image"
	Voice    Kind = "voice"
	Document Kind = "document"
)

// Connectors skip anything larger, before downloading it.
const (
	MaxImageBytes    = 5 << 20
	MaxVoiceBytes    = 16 << 20
	MaxVoiceSeconds  = 600
	MaxDocumentBytes = 10 << 20
	MaxText          = 3000
	maxPages         = 20
)

// A message has at most MaxPerMessage attachments read, and one Gmail run downloads at most MaxFetchBytes, so a
// mail full of pictures costs neither memory nor paid agent calls without bound.
const (
	MaxPerMessage = 5
	MaxFetchBytes = 64 << 20
)

// NotRead is the line that stands for the attachments of a message that were left out.
func NotRead(n int) string {
	return "[" + strconv.Itoa(n) + " attachments not read]"
}

type File struct {
	Kind Kind
	MIME string
	Name string
	Data []byte
}

// Transcriber turns a voice note into text. Whisper talks to a local whisper.cpp server; an external
// speech-to-text API can implement it too.
type Transcriber interface {
	Transcribe(ctx context.Context, audio []byte, mime string) (string, error)
}

type Reader struct {
	Transcriber Transcriber
}

func clip(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= MaxText {
		return s
	}
	return string([]rune(s)[:MaxText]) + "…"
}

// Text describes a file in one bracketed line. Pictures go to the source's own agent, so they stay in its lane;
// d is nil when that agent cannot see images.
func (r Reader) Text(ctx context.Context, d agents.Describer, f File) string {
	switch f.Kind {
	case Image:
		if d == nil {
			return "[image not read]"
		}
		text, err := d.Describe(ctx, f.Data, f.MIME)
		if text = clip(text); err != nil || text == "" {
			return "[image not read]"
		}
		return "[image: " + text + "]"
	case Voice:
		if r.Transcriber == nil {
			return "[voice note not transcribed]"
		}
		text, err := r.Transcriber.Transcribe(ctx, f.Data, f.MIME)
		if text = clip(text); err != nil || text == "" {
			return "[voice note not transcribed]"
		}
		return "[voice note transcript: " + text + "]"
	case Document:
		text, err := pdfText(f)
		if text = clip(text); err != nil || text == "" {
			return fmt.Sprintf("[document %s not read]", f.Name)
		}
		return fmt.Sprintf("[document %s: %s]", f.Name, text)
	}
	return ""
}

func pdfText(f File) (text string, err error) {
	if f.MIME != "application/pdf" {
		return "", errors.New("not a PDF")
	}
	// The PDF parser panics on some malformed files.
	defer func() {
		if recover() != nil {
			text, err = "", errors.New("unreadable PDF")
		}
	}()
	r, err := pdf.NewReader(bytes.NewReader(f.Data), int64(len(f.Data)))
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

// Whisper calls the /inference endpoint of a whisper.cpp server started with --convert, so any audio format works.
type Whisper struct {
	URL  string
	HTTP *http.Client
}

func (w Whisper) Transcribe(ctx context.Context, audio []byte, mime string) (string, error) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", "voice"+extension(mime))
	if err != nil {
		return "", err
	}
	if _, err := part.Write(audio); err != nil {
		return "", err
	}
	for k, v := range map[string]string{"response_format": "json", "temperature": "0.0"} {
		if err := form.WriteField(k, v); err != nil {
			return "", err
		}
	}
	if err := form.Close(); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(w.URL, "/")+"/inference", &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	resp, err := w.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode/100 != 2 {
		return "", fmt.Errorf("whisper answered %d", resp.StatusCode)
	}
	var out struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return "", err
	}
	return strings.TrimSpace(out.Text), nil
}

func extension(mime string) string {
	switch {
	case strings.Contains(mime, "ogg"), strings.Contains(mime, "opus"):
		return ".ogg"
	case strings.Contains(mime, "mpeg"):
		return ".mp3"
	case strings.Contains(mime, "mp4"), strings.Contains(mime, "m4a"):
		return ".m4a"
	case strings.Contains(mime, "wav"):
		return ".wav"
	}
	return ".audio"
}
