package jira

import (
	"strconv"
	"strings"
)

// adfNode is one node of the Atlassian Document Format that Jira uses for comment bodies.
type adfNode struct {
	Type    string         `json:"type"`
	Text    string         `json:"text"`
	Attrs   map[string]any `json:"attrs"`
	Content []adfNode      `json:"content"`
}

func (n adfNode) attr(key string) string {
	if v, ok := n.Attrs[key].(string); ok {
		return v
	}
	return ""
}

// inline renders a node that sits inside a line; ok is false for block nodes.
func (n adfNode) inline() (string, bool) {
	switch n.Type {
	case "text":
		return n.Text, true
	case "hardBreak":
		return "\n", true
	case "mention", "status":
		return n.attr("text"), true
	case "emoji":
		if t := n.attr("text"); t != "" {
			return t, true
		}
		return n.attr("shortName"), true
	case "inlineCard":
		return n.attr("url"), true
	case "date":
		return n.attr("timestamp"), true
	}
	return "", false
}

func adfText(n adfNode) string {
	return strings.TrimSpace(strings.Join(adfLines(n), "\n"))
}

func adfLines(n adfNode) []string {
	if s, ok := n.inline(); ok {
		return splitLines(s)
	}
	switch n.Type {
	case "bulletList", "orderedList", "taskList", "decisionList":
		var out []string
		for i, item := range n.Content {
			marker := "- "
			if n.Type == "orderedList" {
				marker = strconv.Itoa(i+1) + ". "
			}
			for j, line := range adfLines(item) {
				if j == 0 {
					out = append(out, marker+line)
				} else {
					out = append(out, "  "+line)
				}
			}
		}
		return out
	case "tableRow":
		var cells []string
		for _, cell := range n.Content {
			cells = append(cells, strings.Join(adfLines(cell), " "))
		}
		return []string{strings.Join(cells, " | ")}
	case "blockCard", "embedCard":
		return splitLines(n.attr("url"))
	}
	var out []string
	var line strings.Builder
	flush := func() {
		out = append(out, splitLines(line.String())...)
		line.Reset()
	}
	for _, child := range n.Content {
		if s, ok := child.inline(); ok {
			line.WriteString(s)
			continue
		}
		flush()
		out = append(out, adfLines(child)...)
	}
	flush()
	return out
}

func splitLines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, strings.TrimRight(l, " \t"))
		}
	}
	return out
}
