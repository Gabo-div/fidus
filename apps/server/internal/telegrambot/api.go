// Package telegrambot reads and writes as an integration's own Telegram bot, through the Bot API. It decides no
// permission: what may be received or sent is the integrations' business.
package telegrambot

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

const (
	apiTimeout      = 30 * time.Second
	transferTimeout = 2 * time.Minute
	// maxDownload is the largest file the Bot API gives a bot.
	maxDownload = 20 << 20
	// maxAnswer is far more than a hundred updates take.
	maxAnswer = 32 << 20
)

// Every error here is a fixed text: the address of a request holds the token, and so may what a platform or a
// network library says about it.
var (
	ErrBadToken = errors.New("telegrambot: telegram rejected the token")
	// errNotSent is a failure before the request left.
	errNotSent = errors.New("telegrambot: telegram could not be reached")
	// errNoAnswer is a request that may have arrived.
	errNoAnswer = errors.New("telegrambot: no answer from telegram")
)

// tokenForm keeps what was pasted from naming another path or another host, and lets nothing in it be read
// another way in an address.
var tokenForm = regexp.MustCompile(`^[0-9]{1,19}:[A-Za-z0-9_-]{1,100}$`)

// TokenID is the Telegram id of the bot a token is for, the number before its ":", and false for what is not a
// token. The id stays when the token is replaced.
func TokenID(token string) (int64, bool) {
	if !tokenForm.MatchString(token) {
		return 0, false
	}
	number, _, _ := strings.Cut(token, ":")
	id, err := strconv.ParseInt(number, 10, 64)
	return id, err == nil
}

// apiError is a refusal by the Bot API.
type apiError struct {
	code       int
	retryAfter time.Duration
	// description is only matched against, never shown.
	description string
}

func (e *apiError) Error() string { return "telegrambot: telegram answered " + strconv.Itoa(e.code) }

func codeOf(err error) int {
	var refused *apiError
	if errors.As(err, &refused) {
		return refused.code
	}
	return 0
}

type client struct {
	http *http.Client
	base string
}

func newClient(c *http.Client, base string) client {
	own := *c
	own.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	// Each request carries its own deadline; a long poll outlasts the usual one of a client.
	own.Timeout = 0
	return client{http: &own, base: strings.TrimRight(base, "/")}
}

// call asks for a method with in as JSON, and reads the result into out when it is not nil.
func (c client) call(ctx context.Context, token, method string, in, out any, within time.Duration) error {
	body, err := json.Marshal(in)
	if err != nil {
		return errNotSent
	}
	return c.post(ctx, token, method, "application/json", body, out, within)
}

// upload is call with a file, which only a form can carry.
func (c client) upload(ctx context.Context, token, method string, fields map[string]string, field, name string,
	data []byte, out any) error {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for key, value := range fields {
		if err := form.WriteField(key, value); err != nil {
			return errNotSent
		}
	}
	part, err := form.CreateFormFile(field, name)
	if err != nil {
		return errNotSent
	}
	if _, err := part.Write(data); err != nil {
		return errNotSent
	}
	if err := form.Close(); err != nil {
		return errNotSent
	}
	return c.post(ctx, token, method, form.FormDataContentType(), body.Bytes(), out, transferTimeout)
}

func (c client) post(ctx context.Context, token, method, contentType string, body []byte, out any, within time.Duration) error {
	if !tokenForm.MatchString(token) {
		return ErrBadToken
	}
	ctx, cancel := context.WithTimeout(ctx, within)
	defer cancel()
	res, err := c.send(ctx, http.MethodPost, c.base+"/bot"+token+"/"+method, contentType, body)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var env struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		ErrorCode   int             `json:"error_code"`
		Description string          `json:"description"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, maxAnswer)).Decode(&env) != nil {
		if res.StatusCode >= http.StatusBadRequest {
			return &apiError{code: res.StatusCode}
		}
		return errNoAnswer
	}
	if !env.OK {
		return &apiError{code: cmp.Or(env.ErrorCode, res.StatusCode), description: env.Description,
			retryAfter: time.Duration(env.Parameters.RetryAfter) * time.Second}
	}
	if out != nil && json.Unmarshal(env.Result, out) != nil {
		return errNoAnswer
	}
	return nil
}

// send makes one request. Without a connection nothing of it can have left.
func (c client) send(ctx context.Context, method, address, contentType string, body []byte) (*http.Response, error) {
	if ctx.Err() != nil {
		return nil, errNotSent
	}
	var connected atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected.Store(true) }})
	req, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(body))
	if err != nil {
		return nil, errNotSent
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := c.http.Do(req)
	switch {
	case err == nil:
		return res, nil
	case connected.Load():
		return nil, errNoAnswer
	}
	return nil, errNotSent
}

// fetch downloads the file getFile gave the path of, at most max bytes of it.
func (c client) fetch(ctx context.Context, token, path string, max int64) ([]byte, error) {
	parts := strings.Split(path, "/")
	if !tokenForm.MatchString(token) || path == "" || slices.Contains(parts, "..") {
		return nil, transport.ErrGone
	}
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	ctx, cancel := context.WithTimeout(ctx, transferTimeout)
	defer cancel()
	res, err := c.send(ctx, http.MethodGet, c.base+"/file/bot"+token+"/"+strings.Join(parts, "/"), "", nil)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusBadRequest:
		return nil, transport.ErrGone
	case res.StatusCode != http.StatusOK:
		return nil, &apiError{code: res.StatusCode}
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, max+1))
	if err != nil {
		return nil, errNoAnswer
	}
	if int64(len(data)) > max {
		return nil, transport.ErrTooLarge
	}
	return data, nil
}

// What Fidus reads of the Bot API's objects.
type (
	user struct {
		ID        int64  `json:"id"`
		IsBot     bool   `json:"is_bot"`
		FirstName string `json:"first_name"`
		LastName  string `json:"last_name"`
		Username  string `json:"username"`
	}
	chat struct {
		ID        int64  `json:"id"`
		Type      string `json:"type"` // "private", "group", "supergroup" or "channel"
		Title     string `json:"title"`
		FirstName string `json:"first_name"`
		LastName  string `json:"last_name"`
		Username  string `json:"username"`
	}
	// attachment is what an Animation, an Audio, a Document, a Video, a VideoNote, a Voice, a Sticker, a
	// PhotoSize and a File have in common, as far as it is read.
	attachment struct {
		FileID     string `json:"file_id"`
		FileName   string `json:"file_name"`
		MIMEType   string `json:"mime_type"`
		FileSize   int64  `json:"file_size"`
		FilePath   string `json:"file_path"`
		Width      int    `json:"width"`
		Height     int    `json:"height"`
		IsAnimated bool   `json:"is_animated"`
		IsVideo    bool   `json:"is_video"`
	}
	message struct {
		MessageID  int64 `json:"message_id"`
		From       *user `json:"from"`
		SenderChat *chat `json:"sender_chat"`
		Date       int64 `json:"date"`
		Chat       chat  `json:"chat"`

		ForwardOrigin      *struct{} `json:"forward_origin"`
		IsAutomaticForward bool      `json:"is_automatic_forward"`
		ViaBot             *user     `json:"via_bot"`
		SenderBusinessBot  *user     `json:"sender_business_bot"`
		GuestCallerUser    *user     `json:"guest_bot_caller_user"`
		GuestCallerChat    *chat     `json:"guest_bot_caller_chat"`

		ReplyTo *message `json:"reply_to_message"`
		Text    string   `json:"text"`
		Caption string   `json:"caption"`

		Animation *attachment  `json:"animation"`
		Audio     *attachment  `json:"audio"`
		Document  *attachment  `json:"document"`
		Photo     []attachment `json:"photo"`
		Sticker   *attachment  `json:"sticker"`
		Video     *attachment  `json:"video"`
		VideoNote *attachment  `json:"video_note"`
		Voice     *attachment  `json:"voice"`
	}
	update struct {
		ID           int64    `json:"update_id"`
		Message      *message `json:"message"`
		Edited       *message `json:"edited_message"`
		MyChatMember *struct {
			Chat chat  `json:"chat"`
			Date int64 `json:"date"`
			New  struct {
				Status   string `json:"status"`
				IsMember bool   `json:"is_member"` // only said of "restricted"
			} `json:"new_chat_member"`
		} `json:"my_chat_member"`
	}
)
