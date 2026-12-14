// Package provider runs the agent's model with the user's own key.
//
// Provider kinds:
//   - "anthropic": Claude via the official Anthropic Go SDK.
//   - "openai":    any OpenAI-compatible Chat Completions API with tool calling —
//     OpenAI, DeepSeek, OpenRouter, Qwen, Moonshot, Ollama, and compatible gateways.
//   - "fake":      an offline stand-in for demos and tests (only when enabled).
//
// A conversation is kept in a provider-neutral form ([]Message), so the user can
// switch providers between turns. Claude's own replies also keep their native
// form (Raw), so earlier assistant turns go back to it unchanged.
package provider

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

type Config struct {
	Kind    string `json:"kind"`
	BaseURL string `json:"base_url"`
	APIKey  string `json:"-"`
	Model   string `json:"model"`
	// Routing is how OpenRouter picks among the providers serving the
	// model; nil leaves it to OpenRouter.
	Routing *Routing `json:"routing,omitempty"`
}

// Routing is OpenRouter's choice of provider for a model several serve.
// Should the one chosen fail, the next is tried.
type Routing struct {
	// Sort is what to prefer: "price", "throughput" or "latency"; ""
	// leaves it to OpenRouter, which weighs price against reliability.
	Sort string `json:"sort,omitempty"`
	// Order is the providers to try first, in order (their OpenRouter
	// slugs, such as "anthropic" or "deepinfra"): others after them.
	Order []string `json:"order,omitempty"`
	// Ignore is the providers never to use.
	Ignore []string `json:"ignore,omitempty"`
}

// Sorts are Routing's Sort values.
var Sorts = []string{"", "price", "throughput", "latency"}

type sessionKey struct{}

// WithSession marks the requests made with ctx as one conversation's, by an
// id of its own: OpenRouter then keeps them on one provider, whose prompt
// cache the earlier turns filled.
func WithSession(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, sessionKey{}, id)
}

func sessionOf(ctx context.Context) string {
	id, _ := ctx.Value(sessionKey{}).(string)
	return id
}

// Tool is a tool the model may call, with its input's JSON Schema.
type Tool struct {
	Name        string
	Description string
	Schema      map[string]any
}

type ToolCall struct {
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

type ToolResult struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Content string `json:"content"`
	IsError bool   `json:"is_error,omitempty"`
}

// Attachment is a file the user sent with a message: an image (PNG, JPEG,
// GIF or WebP), a PDF, or text (plain, CSV, TSV, Markdown or JSON).
type Attachment struct {
	Name string `json:"name"`
	Type string `json:"type"` // its MIME type
	Data string `json:"data"` // base64
}

// Kind sorts an attachment by how models take it: "image", "pdf" or "text".
func (a Attachment) Kind() string {
	switch {
	case strings.HasPrefix(a.Type, "image/"):
		return "image"
	case a.Type == "application/pdf":
		return "pdf"
	default:
		return "text"
	}
}

// Text is a text attachment's content.
func (a Attachment) Text() string {
	b, _ := base64.StdEncoding.DecodeString(a.Data)
	return string(b)
}

// Message is one turn of a conversation:
//   - "user":      Text, and any Attachments
//   - "assistant": Text and ToolCalls; Provider and Raw hold the provider's own
//     form of the message, replayed as-is to the same provider
//   - "tool":      Results, one for each of the previous message's ToolCalls
type Message struct {
	Role        string          `json:"role"`
	Text        string          `json:"text,omitempty"`
	Attachments []Attachment    `json:"attachments,omitempty"`
	ToolCalls   []ToolCall      `json:"tool_calls,omitempty"`
	Results     []ToolResult    `json:"results,omitempty"`
	Provider    string          `json:"provider,omitempty"`
	Raw         json.RawMessage `json:"raw,omitempty"`
}

// Stop says why the model stopped.
type Stop string

const (
	StopEnd       Stop = "end"        // finished its reply
	StopToolUse   Stop = "tool_use"   // wants the results of its ToolCalls
	StopMaxTokens Stop = "max_tokens" // ran out of output tokens
	StopDeclined  Stop = "declined"   // declined to continue
)

type Client interface {
	// Step sends the conversation and returns the model's next message,
	// calling onText with each fragment of its text as it arrives.
	Step(ctx context.Context, system string, history []Message, tools []Tool, onText func(string) error) (Message, Stop, error)
}

// Error is a user-facing provider error with an HTTP-ish status.
type Error struct {
	Msg    string
	Status int
}

func (e *Error) Error() string { return e.Msg }

func errorf(status int, format string, args ...any) *Error {
	return &Error{Msg: fmt.Sprintf(format, args...), Status: status}
}

// New returns a client for cfg. The fake client is only allowed when allowFake is set.
func New(cfg Config, allowFake bool, httpClient *http.Client) (Client, error) {
	cfg.BaseURL = strings.TrimSpace(cfg.BaseURL)
	cfg.Model = strings.TrimSpace(cfg.Model)
	cfg.APIKey = strings.TrimSpace(cfg.APIKey)
	switch cfg.Kind {
	case "anthropic":
		if cfg.APIKey == "" {
			return nil, errorf(http.StatusUnauthorized, "Add your Anthropic API key in Settings first.")
		}
		return newAnthropic(cfg, httpClient), nil
	case "openai":
		if cfg.Model == "" {
			return nil, errorf(http.StatusBadRequest, "Set a model name in Settings first.")
		}
		return &openAIClient{cfg: cfg, http: httpClient}, nil
	case "fake":
		if allowFake {
			return fakeClient{}, nil
		}
	}
	return nil, errorf(http.StatusBadRequest, "Unknown provider kind %q.", cfg.Kind)
}

func httpError(status int, body []byte) *Error {
	detail := strings.Join(strings.Fields(string(bytes.ToValidUTF8(body, nil))), " ")
	if len(detail) > 400 {
		detail = detail[:400] + "…"
	}
	switch {
	case status == 401 || status == 403:
		return errorf(http.StatusUnauthorized, "Authentication failed (%d). Check your API key. %s", status, detail)
	case status == 429:
		return errorf(http.StatusTooManyRequests, "Rate limited by the provider (429). %s", detail)
	case status == 404:
		return errorf(http.StatusBadRequest, "Endpoint or model not found (404). Check the base URL and model. %s", detail)
	default:
		return errorf(http.StatusBadGateway, "The provider returned HTTP %d. %s", status, detail)
	}
}

// inputOrEmpty is a tool call's input, or {} when it has none.
func inputOrEmpty(in json.RawMessage) json.RawMessage {
	if len(bytes.TrimSpace(in)) == 0 {
		return json.RawMessage(`{}`)
	}
	return in
}
