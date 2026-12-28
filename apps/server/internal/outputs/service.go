// Package outputs sends the owner a summary through their own Telegram bot at the times they choose.
// It writes only to the chat that pressed Start with the output's one-time code.
package outputs

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/secretbox"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
	"github.com/Gabo-div/n8n-assistant/server/internal/telegrambot"
)

type Create struct {
	Name  string
	Token string
	Times []string
	Days  []int
}

type credentials struct {
	Token  string `json:"token"`
	ChatID int64  `json:"chat_id,omitempty"`
}

type Service struct {
	store    *Store
	box      *secretbox.Box
	bot      Bot
	tasks    *tasks.Store
	memory   *memory.Store
	loc      *time.Location
	baseURL  string
	now      func() time.Time
	commands Commands

	mu sync.Mutex
	// failedAt pauses retries of a scheduled summary that could not be sent.
	failedAt map[int64]time.Time
}

func NewService(s *Store, box *secretbox.Box, bot Bot, t *tasks.Store, m *memory.Store, loc *time.Location, baseURL string, now func() time.Time) *Service {
	return &Service{store: s, box: box, bot: bot, tasks: t, memory: m, loc: loc, baseURL: baseURL, now: now, failedAt: map[int64]time.Time{}}
}

func sealContext(id int64) string {
	return "output:" + strconv.FormatInt(id, 10) + ":credentials"
}

func (s *Service) seal(id int64, c credentials) ([]byte, error) {
	raw, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	return s.box.Seal(raw, sealContext(id))
}

func (s *Service) open(ctx context.Context, id int64) (credentials, error) {
	sealed, err := s.store.credentials(ctx, id)
	if err != nil {
		return credentials{}, err
	}
	raw, err := s.box.Open(sealed, sealContext(id))
	if err != nil {
		return credentials{}, errors.New("stored bot token could not be read; add the output again")
	}
	var c credentials
	return c, json.Unmarshal(raw, &c)
}

// UsesBot reports whether an output reads the bot with this Telegram id. A token that cannot be opened is one
// Fidus cannot read with either.
func (s *Service) UsesBot(ctx context.Context, botID int64) (bool, error) {
	list, err := s.store.List(ctx)
	if err != nil {
		return false, err
	}
	for _, out := range list {
		sealed, err := s.store.credentials(ctx, out.ID)
		if errors.Is(err, ErrNotFound) {
			continue // deleted since the list was read
		}
		if err != nil {
			return false, err
		}
		raw, err := s.box.Open(sealed, sealContext(out.ID))
		if err != nil {
			continue
		}
		var c credentials
		if json.Unmarshal(raw, &c) != nil {
			continue
		}
		if id, ok := telegrambot.TokenID(c.Token); ok && id == botID {
			return true, nil
		}
	}
	return false, nil
}

func startCode() string {
	b := make([]byte, 10)
	rand.Read(b)
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b))
}

func startCodeContext(id int64) string {
	return "output:" + strconv.FormatInt(id, 10) + ":start_code"
}

// SealStartCode mints a new one-time start code for output id, sealed for the link_code column.
func SealStartCode(box *secretbox.Box, id int64) (string, error) {
	sealed, err := box.Seal([]byte(startCode()), startCodeContext(id))
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// OpenStartCode reads a code stored by SealStartCode for the same output.
func OpenStartCode(box *secretbox.Box, id int64, stored string) (string, error) {
	sealed, err := base64.StdEncoding.DecodeString(stored)
	if err != nil {
		return "", secretbox.ErrOpen
	}
	code, err := box.Open(sealed, startCodeContext(id))
	if err != nil {
		return "", err
	}
	return string(code), nil
}

func (s *Service) Create(ctx context.Context, c Create) (Output, error) {
	if err := validSchedule(c.Times, c.Days); err != nil {
		return Output{}, err
	}
	// Only a token in its one form says whose it is, which is what keeps a bot to one reader.
	if _, ok := telegrambot.TokenID(c.Token); !ok {
		return Output{}, ErrBadToken
	}
	username, err := s.bot.Username(ctx, c.Token)
	if err != nil {
		return Output{}, err
	}
	if taken, err := s.store.accountTaken(ctx, "@"+username); err != nil {
		return Output{}, err
	} else if taken {
		return Output{}, ErrBotInUse
	}
	id, err := s.store.create(ctx, c.Name, c.Times, c.Days, "@"+username)
	if err != nil {
		return Output{}, err
	}
	sealed, err := s.seal(id, credentials{Token: c.Token})
	if err != nil {
		return Output{}, err
	}
	if err := s.store.setCredentials(ctx, id, sealed); err != nil {
		return Output{}, err
	}
	if _, err := s.newStartCode(ctx, id); err != nil {
		return Output{}, err
	}
	return s.store.Get(ctx, id)
}

func (s *Service) newStartCode(ctx context.Context, id int64) (string, error) {
	stored, err := SealStartCode(s.box, id)
	if err != nil {
		return "", err
	}
	if err := s.store.setStartCode(ctx, id, stored); err != nil {
		return "", err
	}
	return OpenStartCode(s.box, id, stored)
}

// pendingCode returns the pending output's code; a missing or unreadable one, such as a code stored in clear before
// codes were sealed, is replaced.
func (s *Service) pendingCode(ctx context.Context, id int64, stored string) (string, error) {
	if code, err := OpenStartCode(s.box, id, stored); err == nil {
		return code, nil
	}
	return s.newStartCode(ctx, id)
}

// Link reads the bot's new messages and links the private chat that sent /start with this output's code.
func (s *Service) Link(ctx context.Context, id int64) (LinkStatus, error) {
	out, err := s.store.Get(ctx, id)
	if err != nil {
		return LinkStatus{}, err
	}
	if out.Status != StatusPending {
		return LinkStatus{Status: out.Status}, nil
	}
	stored, offset, err := s.store.pairing(ctx, id)
	if err != nil {
		return LinkStatus{}, err
	}
	code, err := s.pendingCode(ctx, id, stored)
	if err != nil {
		return LinkStatus{}, err
	}
	status := LinkStatus{Status: StatusPending, URL: "https://t.me/" + strings.TrimPrefix(out.Account, "@") + "?start=" + code}
	creds, err := s.open(ctx, id)
	if err != nil {
		return status, err
	}
	list, err := s.bot.updates(ctx, creds.Token, offset)
	if err != nil {
		return status, err
	}
	var chat int64
	for _, u := range list {
		offset = max(offset, u.ID+1)
		if m := u.Message; m != nil && m.Chat.Type == "private" && strings.TrimSpace(m.Text) == "/start "+code {
			chat = m.Chat.ID
		}
	}
	if err := s.store.setOffset(ctx, id, offset); err != nil {
		return status, err
	}
	if chat == 0 {
		return status, nil
	}
	creds.ChatID = chat
	sealed, err := s.seal(id, creds)
	if err != nil {
		return status, err
	}
	if err := s.store.link(ctx, id, sealed); err != nil {
		return status, err
	}
	if err := s.bot.Send(ctx, creds.Token, chat, "Fidus is linked. Summaries for <b>"+html.EscapeString(out.Name)+"</b> will arrive here."); err != nil {
		slog.Warn("outputs: welcome message failed", "output", id, "err", err)
	}
	return LinkStatus{Status: StatusConnected}, nil
}

func (s *Service) send(ctx context.Context, out Output) error {
	creds, err := s.open(ctx, out.ID)
	if err == nil && creds.ChatID == 0 {
		err = ErrNotLinked
	}
	var list []tasks.Task
	var facts []memory.Fact
	if err == nil {
		list, err = s.tasks.List(ctx, tasks.Filter{})
	}
	if err == nil {
		facts, err = s.memory.List(ctx, memory.Filter{Status: memory.StatusProposed})
	}
	if err == nil {
		err = s.bot.Send(ctx, creds.Token, creds.ChatID, summary(s.now(), s.loc, s.baseURL, list, facts))
	}
	if err != nil {
		if ferr := s.store.fail(ctx, out.ID, err.Error()); ferr != nil {
			slog.Error("outputs: record failure", "output", out.ID, "err", ferr)
		}
		return err
	}
	return s.store.sent(ctx, out.ID, s.now())
}

func (s *Service) List(ctx context.Context) ([]Output, error) { return s.store.List(ctx) }

func (s *Service) Update(ctx context.Context, id int64, p Patch) (Output, error) {
	return s.store.Update(ctx, id, p)
}

func (s *Service) Delete(ctx context.Context, id int64) error { return s.store.Delete(ctx, id) }

func (s *Service) SendNow(ctx context.Context, id int64) error {
	out, err := s.store.Get(ctx, id)
	if err != nil {
		return err
	}
	if out.Status == StatusPending {
		return ErrNotLinked
	}
	return s.send(ctx, out)
}

// retryPause is how long a scheduled summary that failed waits before the next attempt.
const retryPause = 15 * time.Minute

// SendDue sends every enabled output whose scheduled time has come since its last summary.
func (s *Service) SendDue(ctx context.Context) {
	list, err := s.store.List(ctx)
	if err != nil {
		slog.Error("outputs: list", "err", err)
		return
	}
	now := s.now()
	for _, out := range list {
		if !out.Enabled || out.Status == StatusPending {
			continue
		}
		since := out.CreatedAt
		if out.LastSentAt != nil && out.LastSentAt.After(since) {
			since = *out.LastSentAt
		}
		if _, ok := dueSlot(now, s.loc, out.Times, out.Days, since); !ok {
			continue
		}
		s.mu.Lock()
		last, failed := s.failedAt[out.ID]
		s.mu.Unlock()
		if failed && now.Sub(last) < retryPause {
			continue
		}
		err := s.send(ctx, out)
		s.mu.Lock()
		if err != nil {
			s.failedAt[out.ID] = now
		} else {
			delete(s.failedAt, out.ID)
		}
		s.mu.Unlock()
		if err != nil {
			slog.Warn("outputs: summary failed", "output", out.ID, "err", err)
		}
	}
}

// Run sends scheduled summaries and notices every minute and answers the bot every few seconds, until ctx is cancelled.
func (s *Service) Run(ctx context.Context) {
	minute := time.NewTicker(time.Minute)
	defer minute.Stop()
	poll := time.NewTicker(3 * time.Second)
	defer poll.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-minute.C:
			run, cancel := context.WithTimeout(ctx, 2*time.Minute)
			s.SendDue(run)
			s.Notify(run)
			cancel()
		case <-poll.C:
			run, cancel := context.WithTimeout(ctx, 30*time.Second)
			s.Poll(run)
			cancel()
		}
	}
}
