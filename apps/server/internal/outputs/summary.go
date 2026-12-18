package outputs

import (
	"fmt"
	"html"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Gabo-div/n8n-assistant/server/internal/memory"
	"github.com/Gabo-div/n8n-assistant/server/internal/tasks"
)

const (
	perSection = 10
	maxMessage = 4096
)

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// summary renders the Telegram HTML message. Titles come from messages Fidus read, so every one is escaped.
func summary(now time.Time, loc *time.Location, baseURL string, list []tasks.Task, facts []memory.Fact) string {
	local := now.In(loc)
	startOfDay := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	endOfDay := startOfDay.AddDate(0, 0, 1)

	weekEnd := endOfDay.AddDate(0, 0, 7)
	var review, likely, overdue, today, week, waiting []tasks.Task
	for _, t := range list {
		switch {
		case t.Snoozed(now):
		case t.Status == tasks.StatusReview:
			review = append(review, t)
		case t.Status == tasks.StatusLikelyDone:
			likely = append(likely, t)
		case t.Status == tasks.StatusDone:
		case t.Due == nil:
			if t.Status == tasks.StatusWaiting {
				waiting = append(waiting, t)
			}
		case t.Due.Before(startOfDay):
			overdue = append(overdue, t)
		case t.Due.Before(endOfDay):
			today = append(today, t)
		case t.Due.Before(weekEnd):
			week = append(week, t)
		}
	}
	proposed := 0
	for _, f := range facts {
		if f.Status == memory.StatusProposed {
			proposed++
		}
	}

	// Every line is whole HTML, so the message is cut between lines and never inside a tag or an entity.
	var lines []string
	add := func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }
	section := func(title string, items []tasks.Task, note func(tasks.Task) string) {
		if len(items) == 0 {
			return
		}
		add("\n<b>%s</b>\n", title)
		for i, t := range items {
			if i == perSection {
				add("… and %d more\n", len(items)-perSection)
				break
			}
			add("• %s%s\n", html.EscapeString(t.Title), note(t))
		}
	}
	none := func(tasks.Task) string { return "" }
	section(plural(len(review), "proposal to review", "proposals to review"), review, none)
	section("Probably done, confirm in Fidus", likely, none)
	section("Overdue", overdue, func(t tasks.Task) string { return " (" + t.Due.In(loc).Format("Jan 2") + ")" })
	section("Due today", today, none)
	section("Next 7 days", week, func(t tasks.Task) string { return " (" + t.Due.In(loc).Format("Mon 2") + ")" })
	section("Waiting on", waiting, none)
	if proposed > 0 {
		add("\n<b>%s</b>\n", plural(proposed, "fact to confirm", "facts to confirm"))
	}
	if len(review)+len(overdue)+len(today)+len(week)+len(waiting)+proposed == 0 {
		add("\nNothing needs you right now.\n")
	}

	head := fmt.Sprintf("<b>Fidus · %s</b>\n", local.Format("Mon 2 Jan, 15:04"))
	foot := ""
	if baseURL != "" {
		foot = fmt.Sprintf("\n<a href=\"%s/board?view=review\">Open Fidus</a>", html.EscapeString(baseURL))
	}
	const more = "\n… More in Fidus.\n"
	size := func(s string) int { return utf8.RuneCountInString(s) }
	budget := maxMessage - size(head) - size(foot) - size(more)
	var b strings.Builder
	b.WriteString(head)
	for i, line := range lines {
		if size(line) > budget {
			// A section title left without any item below it would read oddly; drop it too.
			if i > 0 && strings.HasPrefix(lines[i-1], "\n<b>") && b.Len() > 0 {
				trimmed := strings.TrimSuffix(b.String(), lines[i-1])
				b.Reset()
				b.WriteString(trimmed)
			}
			b.WriteString(more)
			break
		}
		budget -= size(line)
		b.WriteString(line)
	}
	b.WriteString(foot)
	return b.String()
}
