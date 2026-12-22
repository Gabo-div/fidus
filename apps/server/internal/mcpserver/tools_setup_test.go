package mcpserver

import (
	"strings"
	"testing"
)

func TestListSources(t *testing.T) {
	f := fixture(t)
	all := result[SourceList](t, connect(t, f.server, f.everything), "list_sources", nil)
	if len(all.Sources) != 2 || all.Notice != notice {
		t.Fatalf("everything: %+v", all.Sources)
	}
	work := result[SourceList](t, connect(t, f.server, f.work), "list_sources", nil)
	if len(work.Sources) != 1 {
		t.Fatalf("work: %+v", work.Sources)
	}
	jira := work.Sources[0]
	if jira.Name != "WORK Jira" || jira.AgentID == nil || *jira.AgentID != f.workAgent.ID || jira.LastError != "WORK boom" ||
		jira.Status != "error" || jira.Account != "WORK-account" || jira.Kind != "jira" {
		t.Errorf("jira: %+v", jira)
	}
}

func chatNames(list []ChatSummary) string {
	out := []string{}
	for _, c := range list {
		out = append(out, c.Name)
	}
	return strings.Join(out, ",")
}

func TestListSourceChats(t *testing.T) {
	f := fixture(t)
	all := connect(t, f.server, f.everything)
	text, failed := call(t, all, "list_source_chats", map[string]any{"source_id": f.whatsapp.ID})
	if failed || strings.Contains(text, `"ref"`) {
		t.Fatalf("whatsapp chats: %v %s", failed, text)
	}
	wa := result[ChatList](t, all, "list_source_chats", map[string]any{"source_id": f.whatsapp.ID})
	if chatNames(wa.Chats) != "PERSONAL chat" || !wa.Chats[0].Selected || wa.Chats[0].Kind != "person" || wa.Notice != notice {
		t.Errorf("whatsapp: %+v", wa)
	}
	if got := result[ChatList](t, all, "list_source_chats", map[string]any{"source_id": f.jira.ID, "selected_only": true}); len(got.Chats) != 0 {
		t.Errorf("selected only: %s", chatNames(got.Chats))
	}
	if got := result[ChatList](t, all, "list_source_chats", map[string]any{"source_id": f.jira.ID, "query": "BOARD"}); chatNames(got.Chats) != "WORK board" {
		t.Errorf("query: %s", chatNames(got.Chats))
	}
	work := connect(t, f.server, f.work)
	for _, id := range []int64{f.whatsapp.ID, 99999} {
		if text, failed := call(t, work, "list_source_chats", map[string]any{"source_id": id}); !failed || !strings.Contains(text, "no source with that id") {
			t.Errorf("source %d: %v %s", id, failed, text)
		}
	}
	if text, failed := call(t, all, "list_source_chats", map[string]any{"source_id": 99999}); !failed || !strings.Contains(text, "no source with that id") {
		t.Errorf("missing source for everything: %v %s", failed, text)
	}
}

func TestListAgents(t *testing.T) {
	f := fixture(t)
	all := result[AgentList](t, connect(t, f.server, f.everything), "list_agents", nil)
	if len(all.Agents) != 2 {
		t.Fatalf("everything: %+v", all.Agents)
	}
	var work AgentSummary
	for _, a := range all.Agents {
		if a.Name == "Work" {
			work = a
		}
	}
	if !work.HasAPIKey || len(work.SourceIDs) != 1 || work.SourceIDs[0] != f.jira.ID || strings.Join(work.Areas, ",") != "Work" {
		t.Errorf("work agent: %+v", work)
	}
	lane := result[AgentList](t, connect(t, f.server, f.work), "list_agents", nil)
	if len(lane.Agents) != 1 || lane.Agents[0].Name != "Work" {
		t.Errorf("work lane: %+v", lane.Agents)
	}
}

func TestListModes(t *testing.T) {
	f := fixture(t)
	names := func(list []ModeSummary) string {
		out := []string{}
		for _, m := range list {
			out = append(out, m.Name)
		}
		return strings.Join(out, ",")
	}
	all := result[ModeList](t, connect(t, f.server, f.everything), "list_modes", nil)
	if names(all.Modes) != "On call,PERSONAL mode,WORK mode" {
		t.Errorf("everything: %s", names(all.Modes))
	}
	work := result[ModeList](t, connect(t, f.server, f.work), "list_modes", nil)
	if names(work.Modes) != "On call,WORK mode" {
		t.Errorf("work: %s", names(work.Modes))
	}
}
