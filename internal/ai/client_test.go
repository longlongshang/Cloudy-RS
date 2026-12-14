package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

// TestStreamCancel checks that cancellation stops callbacks and closes each protocol's in-flight response.
func TestStreamCancel(t *testing.T) {
	for _, tc := range wireCases {
		t.Run(string(tc.protocol), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			closed := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				var first string
				switch tc.protocol {
				case OpenAI:
					first = `{"choices":[{"delta":{"content":"first"}}]}`
				case Anthropic:
					fmt.Fprint(w, "data: {\"type\":\"content_block_start\",\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
					first = `{"type":"content_block_delta","delta":{"type":"text_delta","text":"first"}}`
				case Gemini:
					first = `{"candidates":[{"content":{"parts":[{"text":"first"}]}}]}`
				}
				fmt.Fprintf(w, "data: %s\n\ndata: %s\n\n", first, first)
				w.(http.Flusher).Flush()
				select {
				case <-r.Context().Done():
					close(closed)
				case <-ctx.Done():
					// The client cancellation is also checked below on the server.
					select {
					case <-r.Context().Done():
						close(closed)
					case <-time.After(time.Second):
					}
				}
			}))
			defer server.Close()
			client := NewClient(Vendor{Protocol: tc.protocol, BaseURL: server.URL + "/api"}, "test-key", "test-model")
			var chunks []string
			_, err := client.Stream(ctx, Request{}, func(s string) {
				chunks = append(chunks, s)
				cancel()
			})
			var typed *Error
			if !errors.Is(err, context.Canceled) || !errors.As(err, &typed) || typed.Kind != Canceled ||
				!reflect.DeepEqual(chunks, []string{"first"}) {
				t.Fatalf("cancellation = %v, chunks = %v", err, chunks)
			}
			select {
			case <-closed:
			case <-time.After(2 * time.Second):
				t.Fatal("server still has an open request")
			}
		})
	}
}

// TestStreamIdleTimeout checks that a stalled partial SSE line times out and closes the request.
func TestStreamIdleTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {")
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-ctx.Done():
		}
	}))
	defer server.Close()
	client := NewClient(Vendor{Protocol: OpenAI, BaseURL: server.URL}, "test-key", "test-model")
	client.idleTimeout = 25 * time.Millisecond
	_, err := client.Stream(ctx, Request{}, nil)
	checkError(t, err, Timeout, http.StatusOK, "test-key")
	if ctx.Err() != nil {
		t.Fatal("the outer deadline fired instead of the stream idle timeout")
	}
}

// TestProviderErrors checks HTTP and in-stream classification without returning echoed credentials.
func TestProviderErrors(t *testing.T) {
	const key = "sensitive-test-key"
	cases := []struct {
		name     string
		protocol Protocol
		vendor   string
		status   int
		fields   string
		want     ErrorKind
	}{
		{"openai-auth", OpenAI, "openai", 401, `{"code":"invalid_api_key"}`, InvalidKey},
		{"openai-rate", OpenAI, "openai", 429, `{"code":"rate_limit_exceeded"}`, RateLimited},
		{"openai-billing", OpenAI, "openai", 429, `{"type":"insufficient_quota"}`, InsufficientBalance},
		{"openai-model", OpenAI, "openai", 400, `{"code":"model_not_found"}`, ModelNotFound},
		{"deepseek-billing", OpenAI, "deepseek", 402, `{}`, InsufficientBalance},
		{"dashscope-billing", OpenAI, "dashscope", 403, `{"code":"Arrearage"}`, InsufficientBalance},
		{"moonshot-billing", OpenAI, "moonshot", 429, `{"type":"exceeded_current_quota_error"}`, InsufficientBalance},
		{"zhipu-billing", OpenAI, "zhipu", 429, `{"code":1113}`, InsufficientBalance},
		{"zhipu-model", OpenAI, "zhipu", 400, `{"code":"1211"}`, ModelNotFound},
		{"doubao-billing", OpenAI, "doubao", 403, `{"code":"AccountOverdueError"}`, InsufficientBalance},
		{"siliconflow-billing", OpenAI, "siliconflow", 402, `{}`, InsufficientBalance},
		{"siliconflow-model", OpenAI, "siliconflow", 400, `{"code":20012}`, ModelNotFound},
		{"openrouter-billing", OpenAI, "openrouter", 402, `{"code":402}`, InsufficientBalance},
		{"openrouter-in-stream", OpenAI, "openrouter", 200, `{"code":429}`, RateLimited},
		{"claude-auth", Anthropic, "anthropic", 403, `{"type":"permission_error"}`, InvalidKey},
		{"claude-rate", Anthropic, "anthropic", 429, `{"type":"rate_limit_error"}`, RateLimited},
		{"claude-model", Anthropic, "anthropic", 404, `{"type":"not_found_error"}`, ModelNotFound},
		{"claude-billing", Anthropic, "anthropic", 400, `{"message":"Your credit balance is too low"}`, InsufficientBalance},
		{"claude-spend-cap", Anthropic, "anthropic", 429, `{"type":"rate_limit_error","details":{"error_code":"enforced_spend_limit_reached"}}`, InsufficientBalance},
		{"claude-in-stream", Anthropic, "anthropic", 200, `{"type":"overloaded_error"}`, Other},
		{"gemini-auth", Gemini, "gemini", 400, `{"message":"API key not valid"}`, InvalidKey},
		{"gemini-billing", Gemini, "gemini", 429, `{"message":"Insufficient credits"}`, InsufficientBalance},
		{"gemini-rate", Gemini, "gemini", 429, `{"status":"RESOURCE_EXHAUSTED"}`, RateLimited},
		{"gemini-model", Gemini, "gemini", 404, `{"status":"NOT_FOUND"}`, ModelNotFound},
		{"gemini-timeout", Gemini, "gemini", 504, `{"status":"DEADLINE_EXCEEDED"}`, Timeout},
		{"gemini-in-stream", Gemini, "gemini", 200, `{"status":"RESOURCE_EXHAUSTED"}`, RateLimited},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var fields map[string]any
				_ = json.Unmarshal([]byte(tc.fields), &fields)
				fields["message"] = fmt.Sprintf("%v %s", fields["message"], key)
				body := fields
				if tc.vendor != "siliconflow" {
					body = map[string]any{"error": fields}
				}
				data, _ := json.Marshal(body)
				w.WriteHeader(tc.status)
				if tc.status == 200 {
					fmt.Fprintf(w, "event: error\ndata: %s\n\n", data)
				} else {
					fmt.Fprint(w, string(data))
				}
			}))
			defer server.Close()
			client := NewClient(Vendor{ID: tc.vendor, Protocol: tc.protocol, BaseURL: server.URL}, key, "test-model")
			_, err := client.Stream(t.Context(), Request{}, nil)
			checkError(t, err, tc.want, tc.status, key)
		})
	}
}

func checkError(t *testing.T, err error, kind ErrorKind, status int, secret string) {
	t.Helper()
	var typed *Error
	if !errors.As(err, &typed) || typed.Kind != kind || typed.StatusCode != status {
		t.Fatalf("error = %v, want kind %s and HTTP %d", err, kind, status)
	}
	for _, render := range []string{err.Error(), fmt.Sprintf("%+v", err), fmt.Sprintf("%#v", err), typed.UserMessage()} {
		if strings.Contains(render, secret) {
			t.Fatal("error exposes the API key")
		}
	}
}

// TestTransportErrors checks connection failure and caller deadlines without leaking request details.
func TestTransportErrors(t *testing.T) {
	const key = "sensitive-transport-key"
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	c := NewClient(Vendor{Protocol: OpenAI, BaseURL: server.URL + "/" + key}, key, "test-model")
	_, err := c.Stream(t.Context(), Request{}, nil)
	checkError(t, err, ConnectionFailed, 0, key)

	ctx, cancel := context.WithTimeout(t.Context(), 0)
	defer cancel()
	_, err = c.Stream(ctx, Request{}, nil)
	checkError(t, err, Timeout, 0, key)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("error lost the context deadline")
	}
}

// TestCredentialsDoNotFollowRedirects checks that a redirected request cannot send a custom key header elsewhere.
func TestCredentialsDoNotFollowRedirects(t *testing.T) {
	const key = "sensitive-redirect-key"
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("model client followed an API redirect")
	}))
	defer target.Close()
	source := httptest.NewServer(http.RedirectHandler(target.URL, http.StatusTemporaryRedirect))
	defer source.Close()
	c := NewClient(Vendor{Protocol: Anthropic, BaseURL: source.URL}, key, "test-model")
	_, err := c.Stream(t.Context(), Request{}, nil)
	checkError(t, err, Other, http.StatusTemporaryRedirect, key)
}

// TestFakeServer checks that errors leave the scripted reply queue intact and that tool JSON survives chunking.
func TestFakeServer(t *testing.T) {
	args := json.RawMessage(`{"song":"晴天和夜曲"}`)
	server := NewFakeServer(FakeReply{Text: []string{"先听", "这首"}}, FakeReply{
		ToolCalls: []ToolCall{{ID: "fake-tool", Name: "queue", Arguments: args}},
	})
	defer server.Close()
	vendor := Vendor{Protocol: OpenAI, BaseURL: server.URL + "/v1"}
	for key, kind := range map[string]ErrorKind{
		FakeInvalidKey: InvalidKey, FakeRateLimited: RateLimited, FakeInsufficientBalance: InsufficientBalance,
	} {
		code := map[ErrorKind]int{InvalidKey: 401, RateLimited: 429, InsufficientBalance: 402}[kind]
		_, err := NewClient(vendor, key, "test").Stream(t.Context(), Request{}, nil)
		checkError(t, err, kind, code, key)
	}
	client := NewClient(vendor, "normal-key", "test")
	var chunks []string
	answer, err := client.Stream(t.Context(), Request{}, func(s string) { chunks = append(chunks, s) })
	if err != nil || answer.Text != "先听这首" || answer.Usage != nil || !reflect.DeepEqual(chunks, []string{"先听", "这首"}) {
		t.Fatalf("fake text = %+v, chunks = %v, error = %v", answer, chunks, err)
	}
	answer, err = client.Stream(t.Context(), Request{}, nil)
	if err != nil || len(answer.ToolCalls) != 1 || answer.ToolCalls[0].ID != "fake-tool" ||
		answer.ToolCalls[0].Name != "queue" || string(answer.ToolCalls[0].Arguments) != string(args) {
		t.Fatalf("fake calls = %+v, error = %v", answer.ToolCalls, err)
	}
}

// TestParseJSON checks that both fenced and embedded JSON can be decoded and invalid replies fail.
func TestParseJSON(t *testing.T) {
	for _, input := range []string{
		`{"song":"晴天"}`,
		"格式示例 {}。结果如下\n```JSON\n{\"song\":\"晴天\"}\n```\n以上。",
		`结果（不要把 {示例} 当作结果）：{"song":"晴天"}。完毕。`,
	} {
		var result struct{ Song string }
		if err := ParseJSON(input, &result); err != nil || result.Song != "晴天" {
			t.Fatalf("ParseJSON(%q) = %+v, %v", input, result, err)
		}
	}
	var songs []string
	if err := ParseJSON(`这是列表 ["晴天","夜曲"]。`, &songs); err != nil || len(songs) != 2 {
		t.Fatalf("embedded array = %v, %v", songs, err)
	}
	for _, input := range []string{`{broken}`, `"wrong type"`} {
		if err := ParseJSON(input, &songs); err == nil {
			t.Fatalf("accepted %q", input)
		}
	}
}
