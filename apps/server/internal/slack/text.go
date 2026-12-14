package slack

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Gabo-div/n8n-assistant/server/internal/ingest"
	"github.com/Gabo-div/n8n-assistant/server/internal/sources"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

var (
	markup    = regexp.MustCompile(`<([^<>\s][^<>]*)>`)
	entities  = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&")
	mpimNames = regexp.MustCompile(`^mpdm-(.+)-\d+$`)
)

// plainText turns Slack's markup into what a person would read: mentions become names, links their label and
// address. names returns "" for a user it does not know.
func plainText(s string, names func(id string) string) string {
	s = markup.ReplaceAllStringFunc(s, func(m string) string {
		inner := m[1 : len(m)-1]
		target, label, labeled := strings.Cut(inner, "|")
		switch {
		case strings.HasPrefix(target, "@"):
			if labeled {
				return "@" + label
			}
			if name := names(target[1:]); name != "" {
				return "@" + name
			}
			return target
		case strings.HasPrefix(target, "#"):
			if labeled {
				return "#" + label
			}
			return target
		case strings.HasPrefix(target, "!"):
			if labeled {
				return label
			}
			return "@" + strings.SplitN(target[1:], "^", 2)[0]
		case labeled && (label == target || "mailto:"+label == target):
			return label
		case labeled:
			return label + " (" + target + ")"
		}
		return target
	})
	return entities.Replace(s)
}

func clip(s string) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= MaxBody {
		return s
	}
	return string([]rune(s)[:MaxBody]) + "…"
}

// resolver names users by id, from a cache shared by every Poll of this connector. Each Poll asks Slack about
// at most maxLookups new users and stops asking once Slack rate limits or refuses.
func (c *Connector) resolver(ctx context.Context, token, team string) func(id string) string {
	budget := maxLookups
	return func(id string) string {
		if id == "" {
			return ""
		}
		key := team + ":" + id
		c.mu.Lock()
		name, ok := c.names[key]
		c.mu.Unlock()
		if ok || budget <= 0 {
			return name
		}
		budget--
		var res struct {
			User struct {
				Name     string `json:"name"`
				RealName string `json:"real_name"`
				Profile  struct {
					RealName    string `json:"real_name"`
					DisplayName string `json:"display_name"`
				} `json:"profile"`
			} `json:"user"`
		}
		err := c.call(ctx, token, "users.info", url.Values{"user": {id}}, &res)
		if errors.Is(err, errRateLimited) {
			budget = 0
			return ""
		}
		if err != nil {
			return ""
		}
		u := res.User
		name = firstNonEmpty(u.Profile.RealName, u.RealName, u.Profile.DisplayName, u.Name)
		c.mu.Lock()
		if c.names == nil || len(c.names) >= maxCachedNames {
			c.names = map[string]string{}
		}
		c.names[key] = name
		c.mu.Unlock()
		return name
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

func chatName(cv conversation, me identity, names func(string) string) string {
	switch {
	case cv.IsIM:
		return names(cv.User)
	case cv.IsMPIM:
		var people []string
		if m := mpimNames.FindStringSubmatch(cv.Name); m != nil {
			for _, handle := range strings.Split(m[1], "--") {
				if handle != "" && handle != me.User {
					people = append(people, handle)
				}
			}
		}
		if len(people) == 0 {
			return "Group message"
		}
		return strings.Join(people, ", ")
	}
	return "#" + firstNonEmpty(cv.Name, cv.ID)
}

func author(m message, names func(string) string) string {
	if m.User != "" {
		if name := names(m.User); name != "" {
			return name
		}
	}
	if m.BotProfile != nil {
		return firstNonEmpty(m.Username, m.BotProfile.Name, m.User, "Bot")
	}
	return firstNonEmpty(m.Username, m.User, "Bot")
}

func body(m message, names func(string) string) string {
	text := plainText(m.Text, names)
	if strings.TrimSpace(text) == "" {
		var parts []string
		for _, a := range m.Attachments {
			if t := firstNonEmpty(a.Text, a.Pretext, a.Fallback); t != "" {
				parts = append(parts, plainText(t, names))
			}
		}
		text = strings.Join(parts, "\n")
	}
	for _, f := range m.Files {
		text += "\n[file: " + firstNonEmpty(f.Name, f.Title, "attachment") + "]"
	}
	return clip(text)
}

func permalink(base, channel, ts string) string {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return ""
	}
	return "https://" + u.Host + "/archives/" + url.PathEscape(channel) + "/p" + strings.ReplaceAll(ts, ".", "")
}

func chatKind(cv conversation) sources.ChatKind {
	if cv.IsIM {
		return sources.ChatPerson
	}
	return sources.ChatGroup
}

func (c *Connector) convert(p pending, me identity, names func(string) string) ingest.Message {
	msg := ingest.Message{
		ExternalID: p.conv.ID + ":" + p.msg.TS,
		ChatRef:    p.conv.ID,
		ChatName:   chatName(p.conv, me, names),
		ChatKind:   chatKind(p.conv),
		Author:     author(p.msg, names),
		Body:       body(p.msg, names),
		Link:       permalink(me.URL, p.conv.ID, p.msg.TS),
		SentAt:     time.UnixMicro(p.at),
		Kind:       tasks.ContextMessage,
		FromOwner:  p.msg.User != "" && p.msg.User == me.UserID,
	}
	if p.thread != "" && msg.Link != "" {
		msg.Link += "?thread_ts=" + url.QueryEscape(p.thread)
	}
	if p.parent != nil {
		msg.ReplyTo = &ingest.Reply{
			Author:    author(*p.parent, names),
			Body:      body(*p.parent, names),
			FromOwner: p.parent.User != "" && p.parent.User == me.UserID,
		}
	}
	return msg
}
