package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Gabo-div/n8n-assistant/server/internal/auth"
)

var errNoSource = refusal("no source with that id")

type listChatsArgs struct {
	SourceID     int64  `json:"source_id"`
	SelectedOnly bool   `json:"selected_only,omitempty" jsonschema:"only the chats on the source's allow or block list"`
	Query        string `json:"query,omitempty" jsonschema:"words in the chat's name, in any case"`
	pageArgs
}

func (s *Server) addSetupTools(srv *mcp.Server, tok auth.Token) {
	add(srv, s, tok, "list_sources",
		"Lists the sources Fidus reads (email, chats, trackers, feeds): status, agent, account, last read and last error."+untrusted,
		s.listSources)
	add(srv, s, tok, "list_source_chats",
		"Lists the chats, channels or projects Fidus stored for one source, and which ones the owner selected."+untrusted,
		s.listSourceChats)
	add(srv, s, tok, "list_agents",
		"Lists the agents that read the sources: model, areas, the owner's instructions and the sources routed to each.",
		s.listAgents)
	add(srv, s, tok, "list_modes",
		"Lists the owner's modes: situations switched on and off, with the instructions they give the agents.",
		s.listModes)
}

func (s *Server) listSources(ctx context.Context, v view, _ noArgs) (SourceList, error) {
	list, err := s.d.Sources.List(ctx)
	if err != nil {
		return SourceList{}, err
	}
	out := []SourceInfo{}
	for _, src := range list {
		if !v.source(src.ID) {
			continue
		}
		out = append(out, SourceInfo{
			ID: src.ID, Name: src.Name, Kind: string(src.Kind), Enabled: src.Enabled, Status: string(src.Status),
			AgentID: src.ProviderID, Account: src.Account, LastReadAt: s.optStamp(src.LastReadAt), LastError: src.LastError,
			FilterMode: string(src.FilterMode), SelectedChats: src.SelectedChats, SyncMinutes: src.SyncMinutes,
			Instructions: src.Instructions,
		})
	}
	return SourceList{Sources: out, Notice: notice}, nil
}

// listSourceChats reads the chats Fidus stored; it never asks the connector.
func (s *Server) listSourceChats(ctx context.Context, v view, in listChatsArgs) (ChatList, error) {
	list, err := s.d.Sources.List(ctx)
	if err != nil {
		return ChatList{}, err
	}
	found := false
	for _, src := range list {
		found = found || (src.ID == in.SourceID && v.source(src.ID))
	}
	if !found {
		return ChatList{}, errNoSource
	}
	chats, err := s.d.Sources.Chats(ctx, in.SourceID)
	if err != nil {
		return ChatList{}, err
	}
	out := []ChatSummary{}
	for _, c := range chats {
		if (in.SelectedOnly && !c.Selected) || (in.Query != "" && !contains(c.Name, in.Query)) {
			continue
		}
		out = append(out, ChatSummary{Name: c.Name, Kind: string(c.Kind), Selected: c.Selected, LastMessageAt: s.optStamp(c.LastMessageAt)})
	}
	page, p, err := paginate(out, in.Limit, in.Offset)
	if err != nil {
		return ChatList{}, err
	}
	return ChatList{Chats: page, Page: p, Notice: notice}, nil
}

func (s *Server) listAgents(ctx context.Context, v view, _ noArgs) (AgentList, error) {
	agents, err := s.d.Agents.List(ctx)
	if err != nil {
		return AgentList{}, err
	}
	list, err := s.d.Sources.List(ctx)
	if err != nil {
		return AgentList{}, err
	}
	out := []AgentSummary{}
	for _, a := range agents {
		if !v.agentVisible(a.ID) {
			continue
		}
		routed := []int64{}
		for _, src := range list {
			if src.ProviderID != nil && *src.ProviderID == a.ID {
				routed = append(routed, src.ID)
			}
		}
		areas := a.Areas
		if areas == nil {
			areas = []string{}
		}
		out = append(out, AgentSummary{
			ID: a.ID, Name: a.Name, Kind: string(a.Kind), Model: a.Model, BaseURL: a.BaseURL, Areas: areas,
			HasAPIKey: a.HasAPIKey, Instructions: a.Instructions, SystemPrompt: a.SystemPrompt,
			ContextTemplate: a.ContextTemplate, SourceIDs: routed,
		})
	}
	return AgentList{Agents: out}, nil
}

func (s *Server) listModes(ctx context.Context, v view, _ noArgs) (ModeList, error) {
	list, err := s.d.Modes.List(ctx)
	if err != nil {
		return ModeList{}, err
	}
	out := []ModeSummary{}
	for _, m := range list {
		if v.mode(m.ProviderID) {
			out = append(out, ModeSummary{ID: m.ID, Name: m.Name, Instructions: m.Instructions, Active: m.Active, AgentID: m.ProviderID})
		}
	}
	return ModeList{Modes: out}, nil
}
