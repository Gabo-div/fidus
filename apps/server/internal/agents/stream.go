package agents

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// StreamChatter is an agent that can show its reply while it writes it.
type StreamChatter interface {
	ChatStream(ctx context.Context, r ChatRequest, onReply func(string)) (ChatReply, error)
}

const maxStreamed = 4 << 20

// replyReader follows a JSON document as it is written and returns, piece by piece, the decoded text of its top-level
// "reply" string. It never splits a character, and a "reply" key nested deeper is not the reply.
type replyReader struct {
	depth      int
	inString   bool
	escape     bool
	hex        []byte
	high       rune
	afterColon bool
	key        []byte
	keyed      string
	collecting bool
	emitting   bool
	done       bool
	pending    []byte
}

func (r *replyReader) feed(chunk string) string {
	var out []byte
	put := func(b ...byte) {
		switch {
		case r.emitting:
			out = append(out, b...)
		case r.collecting:
			r.key = append(r.key, b...)
		}
	}
	putRune := func(c rune) {
		var buf [utf8.UTFMax]byte
		put(buf[:utf8.EncodeRune(buf[:], c)]...)
	}
	for i := 0; i < len(chunk); i++ {
		b := chunk[i]
		if r.inString {
			switch {
			case r.hex != nil:
				r.hex = append(r.hex, b)
				if len(r.hex) < 4 {
					continue
				}
				c, ok := hexRune(r.hex)
				r.hex = nil
				if !ok {
					continue
				}
				switch {
				case utf16.IsSurrogate(c) && r.high == 0:
					r.high = c
				case r.high != 0:
					putRune(utf16.DecodeRune(r.high, c))
					r.high = 0
				default:
					putRune(c)
				}
			case r.escape:
				r.escape = false
				switch b {
				case 'u':
					r.hex = []byte{}
				case 'n':
					put('\n')
				case 't':
					put('\t')
				case 'r':
					put('\r')
				case 'b':
					put('\b')
				case 'f':
					put('\f')
				default:
					put(b)
				}
			case b == '\\':
				r.escape = true
			case b == '"':
				r.inString = false
				if r.collecting {
					r.keyed, r.key, r.collecting = string(r.key), nil, false
				}
				if r.emitting {
					r.emitting, r.done = false, true
				}
			default:
				put(b)
			}
			continue
		}
		switch b {
		case '{', '[':
			r.depth++
		case '}', ']':
			r.depth--
		case ':':
			if r.depth == 1 {
				r.afterColon = true
			}
		case ',':
			if r.depth == 1 {
				r.afterColon, r.keyed = false, ""
			}
		case '"':
			r.inString = true
			if r.depth == 1 && !r.afterColon {
				r.collecting = true
			} else if r.depth == 1 && r.keyed == "reply" && !r.done {
				r.emitting = true
			}
		}
	}
	r.pending = append(r.pending, out...)
	n := len(r.pending)
	for n > 0 && !utf8.Valid(r.pending[:n]) && len(r.pending)-n < utf8.UTFMax {
		n--
	}
	text := string(r.pending[:n])
	r.pending = append([]byte(nil), r.pending[n:]...)
	return text
}

// hexRune reads the four hex digits of a \u escape.
func hexRune(digits []byte) (rune, bool) {
	var c rune
	for _, d := range digits {
		switch {
		case d >= '0' && d <= '9':
			c = c<<4 | rune(d-'0')
		case d >= 'a' && d <= 'f':
			c = c<<4 | rune(d-'a'+10)
		case d >= 'A' && d <= 'F':
			c = c<<4 | rune(d-'A'+10)
		default:
			return 0, false
		}
	}
	return c, true
}

func streamRequest(ctx context.Context, client *http.Client, url, key string, body any) (*http.Response, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return nil, refusal(resp.StatusCode, data, key)
	}
	return resp, nil
}

func lines(body io.Reader) *bufio.Scanner {
	s := bufio.NewScanner(io.LimitReader(body, maxStreamed))
	s.Buffer(make([]byte, 64<<10), maxStreamed)
	return s
}

func (c OpenAI) ChatStream(ctx context.Context, r ChatRequest, onReply func(string)) (ChatReply, error) {
	body := c.body(call{system: ChatSystemFor(r), prompt: ChatPrompt(r), schema: chatSchema, pictures: ChatPictures(r)})
	body["stream"] = true
	resp, err := streamRequest(ctx, c.HTTP, strings.TrimRight(c.BaseURL, "/")+"/chat/completions", c.Key, body)
	if err != nil {
		return ChatReply{}, err
	}
	defer resp.Body.Close()
	var content strings.Builder
	var reader replyReader
	scan := lines(resp.Body)
	for scan.Scan() {
		data, ok := strings.CutPrefix(scan.Text(), "data:")
		data = strings.TrimSpace(data)
		if !ok || data == "" {
			continue
		}
		if data == "[DONE]" {
			break
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if json.Unmarshal([]byte(data), &chunk) != nil || len(chunk.Choices) == 0 {
			continue
		}
		piece := chunk.Choices[0].Delta.Content
		content.WriteString(piece)
		if text := reader.feed(piece); text != "" {
			onReply(text)
		}
	}
	if err := scan.Err(); err != nil {
		return ChatReply{}, err
	}
	var reply ChatReply
	return reply, decode(content.String(), &reply)
}

func (c ClaudeCode) ChatStream(ctx context.Context, r ChatRequest, onReply func(string)) (ChatReply, error) {
	if c.Key == "" {
		return ChatReply{}, errors.New("this agent has no Claude Code token; paste one in Agents")
	}
	job := map[string]any{"system": ChatSystemFor(r), "prompt": ChatPrompt(r), "schema": chatSchema, "stream": true}
	if c.Model != "" {
		job["model"] = c.Model
	}
	if pictures := ChatPictures(r); len(pictures) > 0 {
		job["images"] = runnerImages(pictures)
	}
	resp, err := streamRequest(ctx, c.HTTP, strings.TrimRight(c.BaseURL, "/")+"/run", c.Key, job)
	if err != nil {
		return ChatReply{}, err
	}
	defer resp.Body.Close()
	var reader replyReader
	scan := lines(resp.Body)
	for scan.Scan() {
		var line struct {
			Type   string          `json:"type"`
			Text   string          `json:"text"`
			Output json.RawMessage `json:"output"`
			Error  string          `json:"error"`
		}
		if json.Unmarshal(scan.Bytes(), &line) != nil {
			continue
		}
		switch line.Type {
		case "delta":
			if text := reader.feed(line.Text); text != "" {
				onReply(text)
			}
		case "error":
			return ChatReply{}, errors.New(line.Error)
		case "result":
			out := string(line.Output)
			var text string
			if json.Unmarshal(line.Output, &text) == nil {
				out = text
			}
			var reply ChatReply
			return reply, decode(out, &reply)
		}
	}
	if err := scan.Err(); err != nil {
		return ChatReply{}, err
	}
	return ChatReply{}, errors.New("the claude service ended without a result")
}
