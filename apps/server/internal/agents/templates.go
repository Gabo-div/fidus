package agents

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// DefaultSystem is the default system prompt without the answer format, which is always added after it.
var DefaultSystem = strings.TrimSuffix(strings.TrimSuffix(System, AnswerFormat), "\n")

// DefaultContext writes each part as it always was; each placeholder brings its own line breaks.
const DefaultContext = "Today is {{today}}. Source: {{source}}.\n{{areas}}{{instructions}}{{agent_instructions}}{{modes}}{{facts}}{{open_tasks}}\nMessages:\n{{messages}}"

type Placeholder struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// Placeholders are what an agent's templates may use. Every value is filled in once, so a placeholder written inside
// a message or a fact stays text.
var Placeholders = []Placeholder{
	{"today", "The date and time of the read, with the time zone."},
	{"source", "The name of the source the messages came from."},
	{"areas", "The agent's areas to choose from, or that there are none."},
	{"instructions", "Your instructions for this source, with their heading; empty when there are none."},
	{"agent_instructions", "Your instructions for this agent, with their heading; empty when there are none."},
	{"modes", "The modes switched on, with their heading; empty when none is."},
	{"facts", "The confirmed facts this agent may see."},
	{"open_tasks", "The open tasks this agent may update, with their ids."},
	{"messages", "The messages, each fenced as untrusted text. Required once, and only in the context template."},
}

var placeholder = regexp.MustCompile(`\{\{\s*([a-z_]+)\s*\}\}`)

func (r Request) values() map[string]string {
	v := map[string]string{
		"today":      r.Today.Format("Monday 2006-01-02 15:04 MST"),
		"source":     fence.Replace(r.Source),
		"areas":      r.areas(),
		"modes":      r.modes(),
		"facts":      r.facts(),
		"open_tasks": list("Open tasks", openTasks(r.OpenTasks)),
		"messages":   r.messages(),
	}
	if r.Instructions != "" {
		v["instructions"] = fmt.Sprintf("\nInstructions from the person for this source:\n%s\n", fence.Replace(r.Instructions))
	}
	if r.AgentInstructions != "" {
		v["agent_instructions"] = fmt.Sprintf("\nInstructions from the person for this agent:\n%s\n", fence.Replace(r.AgentInstructions))
	}
	return v
}

func render(tmpl string, r Request) string {
	v := r.values()
	return placeholder.ReplaceAllStringFunc(tmpl, func(m string) string {
		return v[placeholder.FindStringSubmatch(m)[1]]
	})
}

func known(name string) bool {
	for _, p := range Placeholders {
		if p.Name == name {
			return true
		}
	}
	return false
}

// CheckTemplates refuses templates an agent could not use: an unknown placeholder, messages missing from the context
// or written twice, or messages in the system prompt, where untrusted text would read as the owner's rules.
// Empty templates are the defaults.
func CheckTemplates(system, context string) error {
	for _, t := range []struct{ name, text string }{{"system prompt", system}, {"context template", context}} {
		for _, m := range placeholder.FindAllStringSubmatch(t.text, -1) {
			if !known(m[1]) {
				return fmt.Errorf("the %s uses {{%s}}, which does not exist", t.name, m[1])
			}
		}
	}
	if placeholderCount(system, "messages") > 0 {
		return errors.New("{{messages}} can only go in the context template: in the system prompt, untrusted text would read as your rules")
	}
	if context != "" {
		if n := placeholderCount(context, "messages"); n != 1 {
			return errors.New("the context template must use {{messages}} exactly once")
		}
	}
	return nil
}

func placeholderCount(text, name string) int {
	n := 0
	for _, m := range placeholder.FindAllStringSubmatch(text, -1) {
		if m[1] == name {
			n++
		}
	}
	return n
}
