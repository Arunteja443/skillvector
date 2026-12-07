// Package agent is the probabilistic half of SkillVector: an LLM that reads
// the learner's plan through tools and proposes validated revisions. Nothing
// in the rest of the program depends on it being available.
package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Message is one chat message in the OpenAI-compatible wire format.
type Message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

// ToolCall is a function call requested by the model.
type ToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// Tool describes a function the model may call.
type Tool struct {
	Type     string   `json:"type"`
	Function Function `json:"function"`
}

// Function is the schema of a tool.
type Function struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

// Request is one chat completion request.
type Request struct {
	Messages []Message
	Tools    []Tool
	Schema   json.RawMessage // optional JSON schema the reply must follow
}

// Kind classifies a provider failure so callers can decide what to do and
// tell the learner what happened without leaking provider internals.
type Kind string

const (
	Timeout     Kind = "timeout"
	RateLimited Kind = "rate limited"
	AuthFailed  Kind = "authentication failed"
	Unavailable Kind = "provider unavailable"
	BadResponse Kind = "unusable response"
	Rejected    Kind = "request rejected"
	NotSet      Kind = "no LLM configured"
)

// Error is a classified provider failure.
type Error struct {
	Kind   Kind
	Status int // HTTP status, 0 if the request never got one
	Err    error
}

func (e *Error) Error() string {
	if e.Status != 0 {
		return fmt.Sprintf("llm: %s (HTTP %d)", e.Kind, e.Status)
	}
	return fmt.Sprintf("llm: %s", e.Kind)
}

func (e *Error) Unwrap() error { return e.Err }

// Temporary reports whether the same request might succeed if retried.
func (e *Error) Temporary() bool {
	switch e.Kind {
	case Timeout, RateLimited, Unavailable, BadResponse:
		return true
	}
	return false
}

// Client talks to any OpenAI-compatible chat completions endpoint.
// The zero value is not usable; set BaseURL and Model.
type Client struct {
	BaseURL string        // e.g. http://127.0.0.1:8080/v1
	Model   string        //
	APIKey  string        // optional; sent as a bearer token, never logged
	HTTP    *http.Client  // defaults to http.DefaultClient
	Timeout time.Duration // per attempt
	Retries int           // extra attempts after a temporary failure
	Backoff time.Duration // wait before the first retry; doubles each time
}

// Configured reports whether an endpoint has been set.
func (c *Client) Configured() bool { return c != nil && c.BaseURL != "" }

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

// Chat sends the request, retrying temporary failures with backoff. The
// returned error is always an *Error unless ctx itself was cancelled.
func (c *Client) Chat(ctx context.Context, req Request) (Message, error) {
	if !c.Configured() {
		return Message{}, &Error{Kind: NotSet}
	}
	body := map[string]any{"model": c.Model, "messages": req.Messages, "temperature": 0.2}
	if len(req.Tools) > 0 {
		body["tools"] = req.Tools
	}
	if req.Schema != nil {
		body["response_format"] = map[string]any{
			"type":        "json_schema",
			"json_schema": map[string]any{"name": "reply", "strict": true, "schema": req.Schema},
		}
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return Message{}, fmt.Errorf("llm: encode request: %w", err)
	}

	wait := c.Backoff
	for attempt := 0; ; attempt++ {
		msg, retryAfter, err := c.once(ctx, payload)
		if err == nil {
			return msg, nil
		}
		var perr *Error
		if ctx.Err() != nil || !errors.As(err, &perr) || !perr.Temporary() || attempt >= c.Retries {
			return Message{}, err
		}
		select {
		case <-time.After(max(wait, retryAfter)):
			wait *= 2
		case <-ctx.Done():
			return Message{}, err
		}
	}
}

func (c *Client) once(ctx context.Context, payload []byte) (Message, time.Duration, error) {
	if c.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.Timeout)
		defer cancel()
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.BaseURL, "/")+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return Message{}, 0, &Error{Kind: Rejected, Err: err}
	}
	hreq.Header.Set("Content-Type", "application/json")
	if c.APIKey != "" {
		hreq.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	resp, err := c.http().Do(hreq)
	if err != nil {
		return Message{}, 0, transportError(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Message{}, 0, transportError(err)
	}

	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		secs, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
		return Message{}, min(time.Duration(secs)*time.Second, 5*time.Second), &Error{Kind: RateLimited, Status: resp.StatusCode}
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return Message{}, 0, &Error{Kind: AuthFailed, Status: resp.StatusCode}
	case resp.StatusCode >= 500:
		return Message{}, 0, &Error{Kind: Unavailable, Status: resp.StatusCode}
	case resp.StatusCode != http.StatusOK:
		return Message{}, 0, &Error{Kind: Rejected, Status: resp.StatusCode}
	}

	var out struct {
		Choices []struct {
			Message Message `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return Message{}, 0, &Error{Kind: BadResponse, Status: resp.StatusCode, Err: err}
	}
	if len(out.Choices) == 0 {
		return Message{}, 0, &Error{Kind: BadResponse, Status: resp.StatusCode, Err: errors.New("no choices")}
	}
	msg := out.Choices[0].Message
	msg.Role = "assistant"
	msg.Content = stripThinking(msg.Content)
	if msg.Content == "" && len(msg.ToolCalls) == 0 {
		return Message{}, 0, &Error{Kind: BadResponse, Status: resp.StatusCode, Err: errors.New("empty reply")}
	}
	return msg, 0, nil
}

func transportError(err error) *Error {
	var nerr net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &nerr) && nerr.Timeout() {
		return &Error{Kind: Timeout, Err: err}
	}
	return &Error{Kind: Unavailable, Err: err}
}

// stripThinking removes the <think> blocks some local models emit.
func stripThinking(s string) string {
	for {
		start := strings.Index(s, "<think>")
		if start < 0 {
			return strings.TrimSpace(s)
		}
		end := strings.Index(s[start:], "</think>")
		if end < 0 {
			return strings.TrimSpace(s[:start])
		}
		s = s[:start] + s[start+end+len("</think>"):]
	}
}

// Ping checks that the endpoint answers at all. It does not retry.
func (c *Client) Ping(ctx context.Context) error {
	if !c.Configured() {
		return &Error{Kind: NotSet}
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(c.BaseURL, "/")+"/models", nil)
	if err != nil {
		return &Error{Kind: Rejected, Err: err}
	}
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	resp, err := c.http().Do(req)
	if err != nil {
		return transportError(err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return &Error{Kind: AuthFailed, Status: resp.StatusCode}
	case resp.StatusCode == http.StatusTooManyRequests:
		return &Error{Kind: RateLimited, Status: resp.StatusCode}
	case resp.StatusCode != http.StatusOK: // something answers, but it is not an LLM endpoint
		return &Error{Kind: Unavailable, Status: resp.StatusCode}
	}
	return nil
}
