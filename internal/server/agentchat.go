package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/xavier-niu/paylist/internal/agent"
	"github.com/xavier-niu/paylist/internal/provider"
	"github.com/xavier-niu/paylist/internal/store"
)

// The agent page: the user talks to a model (their own provider and key) that
// works on their table through Paylist's MCP tools. Each turn connects an MCP
// client to a server for this user over an in-memory transport, so the
// assistant has exactly the tools external agents get at /mcp.

const (
	maxAgentMessageChars = 8000
	maxChatHistory       = 400 // messages in one conversation

	// Files sent with a message: receipts, screenshots, statements, exports.
	maxAttachments    = 5
	maxImageBytes     = 5 << 20  // what Claude takes for one image
	maxFileBytes      = 10 << 20 // a PDF or a text file
	maxAgentTurnBytes = 40 << 20 // the request, files included (base64 adds a third)

	// The longest a turn runs at all; one that stalls is closed sooner, after
	// agentIdleTimeout without progress.
	maxAgentTurnTime = time.Hour
)

var chatIDRe = regexp.MustCompile(`^[a-f0-9]{8,64}$`)

func (s *Server) handleListChats(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r.Context())
	chats, err := s.opts.Store.ListChats(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, err)
		return
	}
	type listed struct {
		store.ChatSummary
		Running bool `json:"running,omitempty"` // a turn is underway
	}
	out := make([]listed, len(chats))
	for i, c := range chats {
		out[i] = listed{c, s.runs.get(u.ID, c.ID) != nil}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetChat(w http.ResponseWriter, r *http.Request) {
	c, err := s.opts.Store.GetChat(r.Context(), currentUser(r.Context()).ID, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "No such conversation.")
		return
	}
	if err != nil {
		s.internalError(w, err)
		return
	}
	out := map[string]any{"chat": c.ChatSummary, "messages": shownMessages(c)}
	// A turn underway: its events come from GET …/stream, from the message
	// after turn_start on (those saved so far are among them).
	if run := s.runs.get(currentUser(r.Context()).ID, c.ID); run != nil {
		out["running"] = true
		out["turn_start"] = run.turnStart
	}
	writeJSON(w, http.StatusOK, out)
}

// shownMessages are a conversation's messages as the page shows them.
func shownMessages(c *store.Chat) []provider.Message {
	var msgs []provider.Message
	_ = json.Unmarshal(c.Messages, &msgs)
	for i := range msgs {
		msgs[i].Raw = nil // the provider's own copy: not needed to show it
	}
	return msgs
}

// handleShareChat shares a conversation with the members of the ledger open,
// to read through a link (#/agent/shared/{share_id}); POST again from another
// ledger to share it with that one instead.
func (s *Server) handleShareChat(w http.ResponseWriter, r *http.Request) {
	l := currentLedger(r.Context())
	share, err := s.opts.Store.ShareChat(r.Context(), currentUser(r.Context()).ID, r.PathValue("id"), l.ID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "No such conversation.")
		return
	}
	if err != nil {
		s.internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"share_id": share, "ledger": map[string]any{"id": l.ID, "name": l.Name, "members": l.Members}})
}

// handleUnshareChat stops sharing a conversation: its link opens it no more.
func (s *Server) handleUnshareChat(w http.ResponseWriter, r *http.Request) {
	if err := s.opts.Store.UnshareChat(r.Context(), currentUser(r.Context()).ID, r.PathValue("id")); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "No such conversation.")
			return
		}
		s.internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleSharedChat is a conversation shared with a ledger, for its members to
// read: 404 if no conversation is shared by this link, 403 for someone not in
// the ledger.
func (s *Server) handleSharedChat(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r.Context())
	share := r.PathValue("share")
	var c *store.Chat
	var ownerID int64
	var owner string
	err := store.ErrNotFound
	if chatIDRe.MatchString(share) {
		c, ownerID, owner, err = s.opts.Store.SharedChat(r.Context(), share)
	}
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "This conversation isn't shared, or no longer is.")
		return
	}
	if err != nil {
		s.internalError(w, err)
		return
	}
	l, err := s.opts.Store.GetLedger(r.Context(), u.ID, c.ShareLedger)
	if errors.Is(err, store.ErrNotMember) {
		writeError(w, http.StatusForbidden, "This conversation is shared with a ledger you haven't joined.")
		return
	}
	if err != nil {
		s.internalError(w, err)
		return
	}
	// Shared by someone who has left the ledger since: not the ledger's any more.
	if _, err := s.opts.Store.GetLedger(r.Context(), ownerID, c.ShareLedger); err != nil {
		writeError(w, http.StatusNotFound, "This conversation isn't shared, or no longer is.")
		return
	}
	mine := ownerID == u.ID
	summary := store.ChatSummary{Title: c.Title, CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt}
	if mine {
		summary = c.ChatSummary // its own id, to continue it
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"chat": summary, "messages": shownMessages(c), "owner": owner, "mine": mine,
		"ledger": map[string]any{"id": l.ID, "name": l.Name},
	})
}

// handleChatStream follows the turn underway in a conversation, from its
// start, as NDJSON (the events of POST /api/agent/chat); with none, it is
// just {"type":"done"}.
func (s *Server) handleChatStream(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r.Context())
	nd := newNDJSON(w)
	defer nd.close()
	if run := s.runs.get(u.ID, r.PathValue("id")); run != nil {
		start := time.Now()
		if !run.follow(r.Context(), nd.send) {
			s.hungUp(u, run.chatID, run.model, start)
		}
		return
	}
	_ = nd.send(map[string]any{"type": "done"})
}

// hungUp logs a turn's stream the browser left before the turn ended (it
// goes on): a proxy closing it, the network, or the page going.
func (s *Server) hungUp(u *store.User, chat, model string, start time.Time) {
	s.opts.Logger.Warn("agent stream abandoned: the browser hung up; the turn goes on",
		"user", u.ID, "chat", chat, "model", model, "after", time.Since(start).Round(time.Second))
}

// handleStopChat stops the turn underway in a conversation.
func (s *Server) handleStopChat(w http.ResponseWriter, r *http.Request) {
	if run := s.runs.get(currentUser(r.Context()).ID, r.PathValue("id")); run != nil {
		run.cancel()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteChat(w http.ResponseWriter, r *http.Request) {
	if run := s.runs.get(currentUser(r.Context()).ID, r.PathValue("id")); run != nil {
		run.cancel()
	}
	if err := s.opts.Store.DeleteChat(r.Context(), currentUser(r.Context()).ID, r.PathValue("id")); err != nil {
		writeError(w, http.StatusNotFound, "No such conversation.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// attachmentTypes are the files the agent takes, by MIME type.
var attachmentTypes = map[string]bool{
	"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true,
	"application/pdf": true,
	"text/plain":      true, "text/csv": true, "text/tab-separated-values": true, "text/markdown": true, "application/json": true,
}

// checkAttachments vets the files sent with a message: what they are, how big,
// and for text, that it is text.
func checkAttachments(in []provider.Attachment) ([]provider.Attachment, error) {
	if len(in) > maxAttachments {
		return nil, fmt.Errorf("Send at most %d files at a time.", maxAttachments)
	}
	out := make([]provider.Attachment, 0, len(in))
	for _, a := range in {
		a.Name = strings.TrimSpace(a.Name)
		if a.Name == "" {
			a.Name = "file"
		}
		if utf8.RuneCountInString(a.Name) > 200 {
			a.Name = string([]rune(a.Name)[:200])
		}
		a.Type = strings.ToLower(strings.TrimSpace(strings.SplitN(a.Type, ";", 2)[0]))
		if !attachmentTypes[a.Type] {
			return nil, fmt.Errorf("%s: the agent takes images (PNG, JPEG, GIF, WebP), PDFs, and text files (TXT, CSV, TSV, Markdown, JSON).", a.Name)
		}
		raw, err := base64.StdEncoding.DecodeString(a.Data)
		if err != nil || len(raw) == 0 {
			return nil, fmt.Errorf("%s: the file couldn't be read.", a.Name)
		}
		limit := maxFileBytes
		if a.Kind() == "image" {
			limit = maxImageBytes
		}
		if len(raw) > limit {
			return nil, fmt.Errorf("%s is larger than %d MB.", a.Name, limit>>20)
		}
		if a.Kind() == "text" && !utf8.Valid(raw) {
			return nil, fmt.Errorf("%s isn't a text file.", a.Name)
		}
		out = append(out, a)
	}
	return out, nil
}

// handleAgentChat starts a turn: {chat_id?, model?, message, attachments?,
// today?}, with the saved model given; else the one the conversation was
// last continued with, if it is still saved; else the default,
// and follows it as NDJSON events. The turn goes on if the page goes; GET
// /api/chats/{id}/stream follows it again, and POST …/stop stops it.
//
//	{"type":"chat","id","title"}            the conversation (new or continued)
//	{"type":"text","text"}                  a fragment of the reply
//	{"type":"tool_call","call"}             a tool the model called…
//	{"type":"tool_result","result"}         …and what it returned
//	{"type":"notice","text"}                the reply was cut short, declined, …
//	{"type":"stopped"}                      it was stopped
//	{"type":"error","error","status"}       the turn failed
//	{"type":"done"}
func (s *Server) handleAgentChat(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r.Context())
	var req struct {
		ChatID      string                `json:"chat_id"`
		Model       string                `json:"model"` // a saved model's id
		Message     string                `json:"message"`
		Attachments []provider.Attachment `json:"attachments"`
		Today       string                `json:"today"`
	}
	if !decodeUpTo(w, r, &req, maxAgentTurnBytes) {
		return
	}
	req.Message = strings.TrimSpace(req.Message)
	files, err := checkAttachments(req.Attachments)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if (req.Message == "" && len(files) == 0) || utf8.RuneCountInString(req.Message) > maxAgentMessageChars {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("Write a message of 1–%d characters.", maxAgentMessageChars))
		return
	}
	var history []provider.Message
	id, title := req.ChatID, req.Message
	if title == "" {
		title = files[0].Name
	}
	if id != "" && !chatIDRe.MatchString(id) {
		writeError(w, http.StatusNotFound, "No such conversation. Start a new one.")
		return
	}
	if id != "" {
		c, err := s.opts.Store.GetChat(r.Context(), u.ID, id)
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "No such conversation. Start a new one.")
			return
		}
		if err != nil {
			s.internalError(w, err)
			return
		}
		if err := json.Unmarshal(c.Messages, &history); err != nil {
			s.internalError(w, err)
			return
		}
		title = c.Title
		if req.Model == "" {
			if _, _, err := s.opts.Store.ModelFor(r.Context(), u.ID, c.Model); err == nil {
				req.Model = c.Model
			}
		}
	} else {
		id = store.NewChatID()
	}
	if req.Model == "" {
		m, _, err := s.opts.Store.ModelFor(r.Context(), u.ID, "")
		if err == nil {
			req.Model = m.ID
		}
	}
	client, cfg, err := s.providerClientFor(r.Context(), u.ID, req.Model)
	if err != nil {
		writeProviderError(w, err)
		return
	}
	if len(history) >= maxChatHistory {
		writeError(w, http.StatusBadRequest, "This conversation is very long. Start a new one.")
		return
	}
	history = append(agent.Complete(history), provider.Message{Role: "user", Text: req.Message, Attachments: files})

	today := time.Now()
	if t, err := store.ParseDate(req.Today); err == nil {
		today = t
	}

	// The turn's own context: it keeps the request's user and ledger, but
	// not its end, so it runs on when the page goes.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), maxAgentTurnTime)
	// Its turns on one provider, through OpenRouter: the cache there holds the ones before.
	ctx = provider.WithSession(ctx, fmt.Sprintf("paylist-%d-%s", u.ID, id))
	run := &agentRun{userID: u.ID, chatID: id, model: cfg.Model, turnStart: len(history), cancel: cancel}
	if !s.runs.start(run) {
		cancel()
		writeError(w, http.StatusConflict, "The agent is still answering in this conversation.")
		return
	}
	session, closeSession, err := s.agentSession(ctx, u, currentLedger(r.Context()))
	if err != nil {
		s.runs.end(run)
		cancel()
		s.internalError(w, err)
		return
	}
	// Save as it goes: the question at once, so the conversation is there
	// even if the turn fails, then after each step.
	save := func(h []provider.Message) {
		b, err := json.Marshal(h)
		if err == nil {
			err = s.opts.Store.SaveChat(context.WithoutCancel(ctx), u.ID, id, title, req.Model, b)
		}
		if err != nil {
			s.opts.Logger.Error("save agent chat", "err", err)
		}
	}
	run.add(map[string]any{"type": "chat", "id": id, "title": title})
	save(history)

	l := currentLedger(r.Context())
	system := agent.SystemPrompt(today, l.Name, l.Currency, l.Role)
	go run.watch(ctx)
	go func() {
		defer cancel()
		defer closeSession()
		defer s.runs.end(run)
		h, err := agent.Run(ctx, client, session, system, history, func(e agent.Event) error {
			run.add(e)
			return nil
		}, func(h []provider.Message) { save(h) })
		save(agent.Complete(h))
		switch {
		case err != nil && run.wasIdle():
			run.add(map[string]any{"type": "error", "error": fmt.Sprintf("The agent made no progress for %d minutes, so the turn was closed.", int(agentIdleTimeout.Minutes())), "status": http.StatusGatewayTimeout})
		case err != nil && errors.Is(ctx.Err(), context.Canceled):
			run.add(map[string]any{"type": "stopped"})
		case err != nil:
			status := http.StatusBadGateway
			var le *provider.Error
			if errors.As(err, &le) {
				status = le.Status
			}
			msg := err.Error()
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				msg = fmt.Sprintf("The turn ran longer than %d minutes and was stopped.", int(maxAgentTurnTime.Minutes()))
			}
			run.add(map[string]any{"type": "error", "error": msg, "status": status})
		}
		run.add(map[string]any{"type": "done"})
	}()

	start := time.Now()
	nd := newNDJSON(w)
	defer nd.close()
	if !run.follow(r.Context(), nd.send) {
		s.hungUp(u, id, cfg.Model, start)
	}
}

// agentSession connects an MCP client to a server whose tools work on u's table.
func (s *Server) agentSession(ctx context.Context, u *store.User, l *store.Ledger) (*mcp.ClientSession, func(), error) {
	return s.mcpSession(ctx, u, l, false)
}

// readTools are the MCP tools that only read a user's ledgers.
var readTools = map[string]bool{
	"list_ledgers": true, "get_profile": true, "list_entries": true, "get_stats": true, "list_months": true,
	"get_history": true, "suggest_entries": true, "list_options": true, "get_exchange_rate": true, "list_subscriptions": true, "list_renewals": true,
}

// mcpSession is an in-memory MCP session for the user, on ledger l unless a
// call names another; with readOnly (a report's), it has only the tools that
// read, on ledger l alone: what a report's suggestion looks into is that ledger.
func (s *Server) mcpSession(ctx context.Context, u *store.User, l *store.Ledger, readOnly bool) (*mcp.ClientSession, func(), error) {
	def := strconv.FormatInt(l.ID, 10)
	srv := s.newMCPServer(func(*mcp.CallToolRequest) (*store.User, string, error) { return u, def, nil }, "agent", readOnly)
	if readOnly {
		names := s.mcpToolNames()
		if len(names) == 0 {
			return nil, nil, errors.New("couldn't list the MCP tools")
		}
		var others []string
		for _, name := range names {
			if !readTools[name] || name == "list_ledgers" {
				others = append(others, name)
			}
		}
		srv.RemoveTools(others...)
	}
	clientT, serverT := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, serverT, nil)
	if err != nil {
		return nil, nil, err
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "paylist-agent", Version: "1.0.0"}, nil)
	cs, err := client.Connect(ctx, clientT, nil)
	if err != nil {
		ss.Close()
		return nil, nil, err
	}
	return cs, func() { cs.Close(); ss.Close() }, nil
}

// mcpToolNames are the names of all the MCP tools (nil if they couldn't be listed).
func (s *Server) mcpToolNames() []string {
	s.toolNamesOnce.Do(func() { s.toolNames = s.listMCPTools() })
	return s.toolNames
}

func (s *Server) listMCPTools() []string {
	ctx := context.Background()
	srv := s.newMCPServer(func(*mcp.CallToolRequest) (*store.User, string, error) { return nil, "", errors.New("no one") }, "", false)
	clientT, serverT := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, serverT, nil)
	if err != nil {
		return nil
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "list", Version: "1"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		return nil
	}
	defer cs.Close()
	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		return nil
	}
	names := make([]string, len(res.Tools))
	for i, t := range res.Tools {
		names[i] = t.Name
	}
	return names
}

func writeProviderError(w http.ResponseWriter, err error) {
	var pe *provider.Error
	if errors.As(err, &pe) {
		writeError(w, pe.Status, pe.Msg)
		return
	}
	writeError(w, http.StatusBadGateway, err.Error())
}
