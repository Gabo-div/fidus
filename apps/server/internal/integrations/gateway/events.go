package gateway

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Gabo-div/n8n-assistant/server/internal/integrations"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/transport"
)

const (
	defaultLimit, maxLimit = 50, 100
	maxWait                = 25 // seconds, within the server's time to write an answer
)

type pollRequest struct {
	Cursor string `json:"cursor"`
	Limit  *int   `json:"limit"`
	Wait   *int   `json:"wait"`
}

type pollAnswer struct {
	Events []event `json:"events"`
	Cursor string  `json:"cursor"`
}

type event struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	*delivered        // nil for a gap
}

type delivered struct {
	Command   string  `json:"command,omitempty"`
	Args      *string `json:"args,omitempty"` // there for every command, empty or not
	SourceID  string  `json:"source_id"`
	Chat      chat    `json:"chat"`
	MessageID string  `json:"message_id"`
	SentAt    string  `json:"sent_at"`
	Forwarded bool    `json:"forwarded"`
	Trigger   trigger `json:"trigger"`
	Content   content `json:"content"`
	Quoted    *quoted `json:"quoted,omitempty"`
}

type chat struct {
	ID       string           `json:"id"`
	SourceID string           `json:"source_id,omitempty"` // in the list of chats only; an event says it beside
	Name     string           `json:"name"`
	Kind     sources.ChatKind `json:"kind"`
}

// trigger is who set the event off, as the platform says; the rest of the event is only data.
type trigger struct {
	By     string  `json:"by"`
	Sender *sender `json:"sender,omitempty"` // of someone else's message, when the platform says who
}

type sender struct {
	ID       string `json:"id,omitempty"`
	Name     string `json:"name"`
	Phone    string `json:"phone,omitempty"`
	Username string `json:"username,omitempty"`
}

type content struct {
	Text  string `json:"text"`
	Files []file `json:"files"`
}

type quoted struct {
	By transport.By `json:"by"`
	content
}

func (s *Server) poll(w http.ResponseWriter, r *http.Request, c caller) {
	var req pollRequest
	if err := decode(r, &req); err != nil {
		badBody(w, err)
		return
	}
	limit, wait := defaultLimit, maxWait
	if req.Limit != nil {
		limit = *req.Limit
	}
	if req.Wait != nil {
		wait = *req.Wait
	}
	if limit < 1 || limit > maxLimit || wait < 0 || wait > maxWait {
		fail(w, http.StatusBadRequest, "limit goes from 1 to 100 and wait from 0 to 25 seconds")
		return
	}
	id := c.integration.ID
	page, err := s.hub.Wait(r.Context(), id, req.Cursor, limit, time.Duration(wait)*time.Second, c.again)
	switch {
	case errors.Is(err, integrations.ErrBusy):
		w.Header().Set("Retry-After", "1")
		fail(w, http.StatusTooManyRequests, "too many polls at once")
		return
	case errors.Is(err, integrations.ErrNoKey):
		unauthorized(w)
		return
	case r.Context().Err() != nil: // the program has gone
		return
	case err != nil:
		serverFault(w, "poll", id, err)
		return
	}
	out := pollAnswer{Events: []event{}, Cursor: page.Cursor}
	for _, e := range page.Events {
		shown, err := s.show(r.Context(), e)
		if err != nil {
			serverFault(w, "poll", id, err)
			return
		}
		out.Events = append(out.Events, shown)
	}
	write(w, http.StatusOK, out)
}

// show is an event as its program may see it.
func (s *Server) show(ctx context.Context, e integrations.Event) (event, error) {
	out := event{ID: e.ID, Type: e.Type}
	if e.Received() == nil {
		return out, nil
	}
	m := e.Message
	identity := integrations.Allows(e.Grant, e.Manifest, integrations.IdentityRead)
	public := func(kind integrations.RefKind, ref string) (string, error) {
		return s.hub.PublicID(ctx, e.IntegrationID, kind, m.SourceID, ref)
	}
	source, err := public(integrations.RefSource, "")
	if err != nil {
		return event{}, err
	}
	chatID, err := public(integrations.RefChat, m.ChatRef)
	if err != nil {
		return event{}, err
	}
	words, err := s.words(ctx, e.IntegrationID, m, e.By, e.ID, identity)
	if err != nil {
		return event{}, err
	}
	d := &delivered{
		SourceID: source, MessageID: e.MessageID, SentAt: m.SentAt.UTC().Format(time.RFC3339), Forwarded: m.Forwarded,
		Chat:    chat{ID: chatID, Name: shownName(m.ChatName, m.ChatRef, identity), Kind: m.ChatKind},
		Trigger: trigger{By: e.By, Sender: words.sender},
		Content: words.content, Quoted: words.quoted,
	}
	if e.Command != "" {
		args := hideMentions(e.Args, m.Mentions, identity)
		d.Command, d.Args = e.Command, &args
	}
	out.delivered = d
	return out, nil
}

// words is who and what a message says, as a program may see it, in an event or read back from its chat.
type words struct {
	sender  *sender // of someone else's message, when the platform says who
	content content
	quoted  *quoted
}

// words writes m for a program. eventID is the event that delivered it to the program, "" for none.
func (s *Server) words(ctx context.Context, integrationID int64, m transport.Message, by, eventID string,
	identity bool) (words, error) {
	text := func(written string) string { return hideMentions(written, m.Mentions, identity) }
	out := words{content: content{Text: text(m.Text), Files: showFiles(eventID, false, m.Files)}}
	if by == "other" && (m.SenderRef != "" || m.SenderName != "") {
		who := &sender{Name: shownName(m.SenderName, m.SenderRef, identity)}
		if m.SenderRef != "" {
			id, err := s.hub.PublicID(ctx, integrationID, integrations.RefUser, m.SourceID, m.SenderRef)
			if err != nil {
				return words{}, err
			}
			who.ID = id
		}
		if identity {
			who.Phone, who.Username = m.SenderPhone, m.SenderUsername
		}
		out.sender = who
	}
	if q := m.Quoted; q != nil {
		written := text(q.Text)
		// A quote comes without its list of mentions, so whatever looks like one goes.
		if !identity {
			written = numberMention.ReplaceAllString(written, hidden)
		}
		out.quoted = &quoted{By: q.By, content: content{Text: written, Files: showFiles(eventID, true, q.Files)}}
	}
	return out, nil
}

const (
	unknown = "Unknown"
	hidden  = "@" + unknown
)

var (
	// A phone number as a name may carry one: seven digits or more, however they are spaced and marked.
	numberInName = regexp.MustCompile(`[+(\[\p{Cf}]*\p{Nd}(?:[\s\p{Z}\p{Pd}\p{Cf}\p{M}.+()\[\]]*\p{Nd}){6,}[)\]\p{Cf}]*`)
	handleFirst  = regexp.MustCompile(`^[\s\p{Z}\p{Cf}(\[]*@[\p{L}\p{N}_.]+[)\]\p{Cf}]*`)
	// How a platform writes the mention of a number in a text.
	numberMention = regexp.MustCompile(`@\p{Nd}{7,}`)
)

// shownName is a name of a chat or a person as a program may see it. Without identity.read it must hold no
// number or username, which is what an account with no other name is called. File names are not cleaned:
// they are content the sender wrote, like the text.
func shownName(name, ref string, identity bool) string {
	if identity {
		return name
	}
	// A chat nobody could name is called by its ref.
	if name == ref {
		return unknown
	}
	name = handleFirst.ReplaceAllString(numberInName.ReplaceAllString(name, ""), "")
	name = strings.Join(strings.Fields(name), " ")
	return cmp.Or(name, unknown)
}

// hideMentions takes out of a text the numbers the platform put there to mention people.
func hideMentions(text string, mentions []string, identity bool) string {
	if identity || len(mentions) == 0 {
		return text
	}
	// The longest first, so that no mention leaves the end of another behind.
	longest := slices.SortedFunc(slices.Values(mentions), func(a, b string) int { return len(b) - len(a) })
	pairs := make([]string, 0, 2*len(longest))
	for _, mention := range longest {
		pairs = append(pairs, mention, hidden)
	}
	return strings.NewReplacer(pairs...).Replace(text)
}
