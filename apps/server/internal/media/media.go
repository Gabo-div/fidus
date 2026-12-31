// Package media turns pictures, voice notes and PDFs from the sources into text the agents can read.
// The text is as untrusted as the messages it came with.
package media

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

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

// A message has at most MaxPerMessage attachments read, a source at most MaxPerDay a day and one sender at most
// MaxPerSenderPerDay of those, and one Gmail run
// downloads at most MaxFetchBytes, so a mail full of pictures costs neither memory nor paid agent calls without bound.
const (
	MaxPerMessage      = 5
	MaxPerDay          = 100
	MaxPerSenderPerDay = 20
	MaxFetchBytes      = 64 << 20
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

// Transcriber turns a voice note into text. TinyASR does it on this machine; an external speech-to-text API can
// implement it too.
type Transcriber interface {
	Transcribe(ctx context.Context, audio []byte, mime string) (string, error)
}

type Reader struct {
	Transcriber Transcriber
	PDF         PDFParser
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
		text, err := r.pdfText(ctx, f)
		if text = clip(text); err != nil || text == "" {
			return fmt.Sprintf("[document %s not read]", f.Name)
		}
		return fmt.Sprintf("[document %s: %s]", f.Name, text)
	}
	return ""
}

func (r Reader) pdfText(ctx context.Context, f File) (string, error) {
	if f.MIME != "application/pdf" {
		return "", errors.New("not a PDF")
	}
	p := r.PDF
	if p == nil {
		p = Self()
	}
	return p.Parse(ctx, f.Data)
}
