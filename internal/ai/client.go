// Package ai sends a conversation to a model and reads its streamed reply.
package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Role string

const (
	User       Role = "user"
	Assistant  Role = "assistant"
	ToolResult Role = "tool"
)

// Message is one turn. A tool result uses Text for its output and ToolCallID
// to refer to a call in the preceding assistant turn.
type Message struct {
	Role       Role
	Text       string
	Images     [][]byte
	ToolCalls  []ToolCall
	ToolCallID string

	reasoning        string
	reasoningDetails []json.RawMessage
	anthropicBlocks  []object
	geminiParts      []geminiPart
}

type Tool struct {
	Name        string
	Description string
	Schema      json.RawMessage
}

type ToolCall struct {
	ID        string
	Name      string
	Arguments json.RawMessage
}

type Request struct {
	System   string
	Messages []Message
	Tools    []Tool
}

type Usage struct {
	InputTokens  int
	OutputTokens int
	TotalTokens  int
}

// Response holds the final answer. Usage is nil when the vendor omits it.
type Response struct {
	Text      string
	ToolCalls []ToolCall
	Usage     *Usage

	reasoning        string
	reasoningDetails []json.RawMessage
	anthropicBlocks  []object
	geminiParts      []geminiPart
}

// AssistantMessage carries the answer and the vendor's continuation data into
// the next request. Append this turn before adding its tool results in call order.
func (r Response) AssistantMessage() Message {
	return Message{Role: Assistant, Text: r.Text, ToolCalls: r.ToolCalls,
		reasoning: r.reasoning, reasoningDetails: r.reasoningDetails,
		anthropicBlocks: r.anthropicBlocks, geminiParts: r.geminiParts}
}

type Client struct {
	vendor      Vendor
	key         string
	model       string
	idleTimeout time.Duration
}

const streamIdleTimeout = 60 * time.Second

// NewClient uses the first preset if model is empty.
func NewClient(vendor Vendor, key, model string) *Client {
	if model == "" && len(vendor.Models) > 0 {
		model = vendor.Models[0]
	}
	return &Client{vendor: vendor, key: key, model: model, idleTimeout: streamIdleTimeout}
}

var modelHTTP = &http.Client{
	Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		IdleConnTimeout:       90 * time.Second,
	},
	// Custom credential headers must never follow a redirect.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Stream calls onText synchronously for every nonempty text fragment. Keep the
// callback short so it does not delay reading the stream or honoring cancellation.
func (c *Client) Stream(ctx context.Context, request Request, onText func(string)) (Response, error) {
	if err := ctx.Err(); err != nil {
		return Response{}, requestError(err, 0)
	}
	base := strings.TrimRight(c.vendor.BaseURL, "/")
	headers := make(http.Header)
	var endpoint string
	var payload any
	switch c.vendor.Protocol {
	case OpenAI:
		endpoint = base + "/chat/completions"
		headers.Set("Authorization", "Bearer "+c.key)
		payload = c.openAIRequest(request)
	case Anthropic:
		endpoint = base + "/messages"
		headers.Set("x-api-key", c.key)
		headers.Set("anthropic-version", "2023-06-01")
		payload = c.anthropicRequest(request)
	case Gemini:
		model := strings.TrimPrefix(c.model, "models/")
		endpoint = base + "/models/" + url.PathEscape(model) + ":streamGenerateContent?alt=sse"
		headers.Set("x-goog-api-key", c.key)
		payload = geminiRequest(request)
	default:
		return Response{}, &Error{Kind: Other}
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return Response{}, &Error{Kind: Other}
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return Response{}, &Error{Kind: Other}
	}
	req.Header = headers
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")

	resp, err := modelHTTP.Do(req)
	if err != nil {
		return Response{}, requestError(contextOrError(ctx, err), 0)
	}
	defer resp.Body.Close()
	body := idleReader{body: resp.Body, timeout: c.idleTimeout, cancel: cancel}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		data, err := io.ReadAll(io.LimitReader(body, 64<<10))
		if ctx.Err() != nil {
			return Response{}, requestError(contextOrError(ctx, err), resp.StatusCode)
		}
		return Response{}, providerError(c.vendor.ID, resp.StatusCode, data)
	}

	var result Response
	var answer strings.Builder
	emit := func(chunk string) {
		if chunk != "" && ctx.Err() == nil {
			answer.WriteString(chunk)
			if onText != nil {
				onText(chunk)
			}
		}
	}
	stream := eventStream{ctx: ctx, body: body, vendor: c.vendor.ID, status: resp.StatusCode}
	switch c.vendor.Protocol {
	case OpenAI:
		err = readOpenAI(stream, &result, emit)
	case Anthropic:
		err = readAnthropic(stream, &result, emit)
	case Gemini:
		err = readGemini(stream, &result, emit)
	}
	if ctx.Err() != nil {
		return Response{}, requestError(contextOrError(ctx, err), resp.StatusCode)
	}
	if err != nil {
		var apiError *Error
		if errors.As(err, &apiError) {
			return Response{}, apiError
		}
		return Response{}, requestError(err, resp.StatusCode)
	}
	result.Text = answer.String()
	return result, nil
}

func contextOrError(ctx context.Context, err error) error {
	if context.Cause(ctx) == errIdle {
		return errIdle
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

type object = map[string]any

var emptyObject = json.RawMessage("{}")

func toolArguments(call ToolCall) json.RawMessage {
	if len(call.Arguments) == 0 {
		return emptyObject
	}
	return call.Arguments
}

func toolSchema(tool Tool) json.RawMessage {
	if len(tool.Schema) == 0 {
		return json.RawMessage(`{"type":"object"}`)
	}
	return tool.Schema
}

func imageMIME(image []byte) string {
	// The caller supplies PNG or JPEG bytes.
	if len(image) >= 2 && image[0] == 0xff && image[1] == 0xd8 {
		return "image/jpeg"
	}
	return "image/png"
}
