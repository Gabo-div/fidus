package outputs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

const BotAPI = "https://api.telegram.org"

var ErrBadToken = errors.New("outputs: telegram rejected the bot token")

// APIError is an answer from the Bot API; it never contains the token.
type APIError struct {
	Code        int
	Description string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("telegram answered %d: %s", e.Code, e.Description)
}

// Bot calls the Telegram Bot API. Only Fidus's own bot sends, and only to the chat the owner linked.
type Bot struct {
	HTTP *http.Client
	Base string
}

func (b Bot) call(ctx context.Context, token, method string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.Base+"/bot"+token+"/"+method, bytes.NewReader(body))
	if err != nil {
		return errors.New("telegram bot api: bad request")
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := b.HTTP.Do(req)
	if err != nil {
		// The transport error repeats the URL, which holds the token.
		return errors.New("telegram bot api could not be reached")
	}
	defer res.Body.Close()
	var env struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		ErrorCode   int             `json:"error_code"`
		Description string          `json:"description"`
	}
	if err := json.NewDecoder(res.Body).Decode(&env); err != nil {
		return fmt.Errorf("telegram bot api answered %d", res.StatusCode)
	}
	if !env.OK {
		return &APIError{Code: env.ErrorCode, Description: env.Description}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(env.Result, out)
}

func (b Bot) Username(ctx context.Context, token string) (string, error) {
	var me struct {
		Username string `json:"username"`
	}
	err := b.call(ctx, token, "getMe", struct{}{}, &me)
	var api *APIError
	if errors.As(err, &api) && (api.Code == 401 || api.Code == 404) {
		return "", ErrBadToken
	}
	return me.Username, err
}

type chat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"`
}

type botMessage struct {
	MessageID int64  `json:"message_id"`
	Text      string `json:"text"`
	Chat      chat   `json:"chat"`
	// Date is when the message was sent, in Unix seconds; 0 when Telegram no longer shows the message.
	Date int64 `json:"date"`
}

type update struct {
	ID       int64       `json:"update_id"`
	Message  *botMessage `json:"message"`
	Callback *struct {
		ID   string `json:"id"`
		Data string `json:"data"`
		From struct {
			ID int64 `json:"id"`
		} `json:"from"`
		Message *botMessage `json:"message"`
	} `json:"callback_query"`
}

type button struct {
	Text string `json:"text"`
	Data string `json:"callback_data"`
}

func (b Bot) updates(ctx context.Context, token string, offset int64) ([]update, error) {
	var list []update
	err := b.call(ctx, token, "getUpdates", map[string]any{"offset": offset, "timeout": 0, "allowed_updates": []string{"message", "callback_query"}}, &list)
	var api *APIError
	if errors.As(err, &api) && api.Code == 409 {
		return nil, errors.New("this bot has a webhook, so another app already uses it; create a new bot for Fidus with @BotFather")
	}
	return list, err
}

func (b Bot) Send(ctx context.Context, token string, chatID int64, text string) error {
	return b.SendButtons(ctx, token, chatID, text, nil)
}

// SendButtons sends an HTML message with one row per button row.
func (b Bot) SendButtons(ctx context.Context, token string, chatID int64, text string, rows [][]button) error {
	body := map[string]any{"chat_id": chatID, "text": text, "parse_mode": "HTML", "link_preview_options": map[string]bool{"is_disabled": true}}
	if len(rows) > 0 {
		body["reply_markup"] = map[string]any{"inline_keyboard": rows}
	}
	return b.call(ctx, token, "sendMessage", body, nil)
}

func (b Bot) answer(ctx context.Context, token, callbackID, text string) error {
	return b.call(ctx, token, "answerCallbackQuery", map[string]any{"callback_query_id": callbackID, "text": text}, nil)
}

// edit replaces a message's text, which also removes its buttons.
func (b Bot) edit(ctx context.Context, token string, chatID, messageID int64, text string) error {
	return b.call(ctx, token, "editMessageText", map[string]any{"chat_id": chatID, "message_id": messageID, "text": text, "parse_mode": "HTML", "link_preview_options": map[string]bool{"is_disabled": true}}, nil)
}
