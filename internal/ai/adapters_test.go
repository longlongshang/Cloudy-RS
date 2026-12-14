package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

type wireCase struct {
	protocol   Protocol
	path       string
	authHeader string
	authValue  string
	toolStream string
	textStream string
	wantUsage  Usage
	firstJSON  []string
	nextJSON   []string
}

var wireCases = []wireCase{
	{
		protocol: OpenAI, path: "/api/chat/completions", authHeader: "Authorization", authValue: "Bearer test-key",
		toolStream: `: heartbeat

data: {"choices":[{"index":0,"delta":{"reasoning_content":"private","reasoning_details":[{"type":"reasoning.text","index":0,"text":"think"}],"tool_calls":[{"index":1,"id":"call-2","function":{"name":"search","arguments":"{\"q\":"}},{"index":0,"id":"call-1","function":{"name":"search","arguments":"{\"q\":\"晴"}}]}}]}

data: {"choices":[{"index":0,"delta":{"reasoning_details":[{"type":"reasoning.text","index":0,"signature":"signed"}],"tool_calls":[{"index":0,"function":{"arguments":"天\"}"}},{"index":1,"function":{"arguments":"\"夜曲\"}"}}]}}]}

data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}

data: [DONE]

`,
		textStream: `data: {"choices":[{"index":0,"delta":{"content":"找到"}}]}

data: {"choices":[{"index":0,"delta":{"content":"两首歌"},"finish_reason":"stop"}]}

data: {"choices":[],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}

data: [DONE]

`,
		wantUsage: Usage{5, 2, 7},
		firstJSON: []string{
			`"role":"system"`, `"content":"挑歌"`, `"model":"test-model"`, `"stream":true`,
			`"url":"data:image/png;base64,iVBORw=="`, `"url":"data:image/jpeg;base64,/9j/AA=="`,
			`"parameters":{"type":"object","properties":{"q":{"type":"string"}}}`,
		},
		nextJSON: []string{
			`"role":"assistant"`, `"reasoning_content":"private"`, `"id":"call-1"`,
			`"reasoning_details":[{"type":"reasoning.text","index":0,"text":"think"},{"type":"reasoning.text","index":0,"signature":"signed"}]`,
			`"arguments":"{\"q\":\"晴天\"}"`, `"role":"tool"`, `"tool_call_id":"call-2"`, `"content":"找到了夜曲"`,
		},
	},
	{
		protocol: Anthropic, path: "/api/messages", authHeader: "x-api-key", authValue: "test-key",
		toolStream: `event: content_block_start
data: {"type":"content_block_start","index":2,"content_block":{"type":"thinking","thinking":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":2,"delta":{"type":"thinking_delta","thinking":"private"}}

event: content_block_delta
data: {"type":"content_block_delta","index":2,"delta":{"type":"signature_delta","signature":"signed"}}

event: content_block_stop
data: {"type":"content_block_stop","index":2}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"call-1","name":"search","input":{}}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"q\":\"晴"}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"天\"}"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: content_block_start
data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"call-2","name":"search","input":{"q":"夜曲"}}}

event: content_block_stop
data: {"type":"content_block_stop","index":1}

event: message_stop
data: {"type":"message_stop"}

`,
		textStream: `event: message_start
data: {"type":"message_start","message":{"usage":{"input_tokens":4,"cache_read_input_tokens":1,"output_tokens":1}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"找到"}}

event: ping
data: {"type":"ping"}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"两首歌"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","usage":{"output_tokens":2}}

event: message_stop
data: {"type":"message_stop"}

`,
		wantUsage: Usage{5, 2, 7},
		firstJSON: []string{
			`"system":"挑歌"`, `"model":"test-model"`, `"stream":true`, `"max_tokens":8192`,
			`"data":"iVBORw==","media_type":"image/png","type":"base64"`,
			`"data":"/9j/AA==","media_type":"image/jpeg","type":"base64"`,
			`"input_schema":{"type":"object","properties":{"q":{"type":"string"}}}`,
		},
		nextJSON: []string{
			`"role":"assistant"`, `{"signature":"signed","thinking":"private","type":"thinking"}`,
			`"id":"call-1","input":{"q":"晴天"},"name":"search","type":"tool_use"`,
			`"content":"找到了夜曲","tool_use_id":"call-2","type":"tool_result"`,
		},
	},
	{
		protocol: Gemini, path: "/api/models/test-model:streamGenerateContent?alt=sse", authHeader: "x-goog-api-key", authValue: "test-key",
		toolStream: `data: {"candidates":[{"content":{"parts":[{"thought":true,"text":"private","thoughtSignature":"dGhvdWdodA=="}]}}]}

data: {"candidates":[{"content":{"parts":[{"functionCall":{"name":"search","args":{"q":"晴天"}},"thoughtSignature":"Y2FsbA=="}]}}]}

data: {"candidates":[{"content":{"parts":[{"functionCall":{"id":"call-2","name":"search","args":{"q":"夜曲"}}}]},"finishReason":"STOP"}]}

`,
		textStream: `data: {"candidates":[{"content":{"parts":[{"text":"找到"}]}}]}

data: {"candidates":[{"content":{"parts":[{"text":"两首歌"}]},"finishReason":"STOP"}],
data: "usageMetadata":{"promptTokenCount":5,"candidatesTokenCount":2,"totalTokenCount":7}}

`,
		wantUsage: Usage{5, 2, 7},
		firstJSON: []string{
			`"systemInstruction":{"parts":[{"text":"挑歌"}]}`,
			`"inlineData":{"mimeType":"image/png","data":"iVBORw=="}`,
			`"inlineData":{"mimeType":"image/jpeg","data":"/9j/AA=="}`,
			`"parametersJsonSchema":{"type":"object","properties":{"q":{"type":"string"}}}`,
		},
		nextJSON: []string{
			`"role":"model"`, `"thoughtSignature":"dGhvdWdodA=="`,
			`"thoughtSignature":"Y2FsbA==","functionCall":{"name":"search","args":{"q":"晴天"}}`,
			`"functionResponse":{"name":"search","response":{"found":"晴天"}}`,
			`"functionResponse":{"id":"call-2","name":"search","response":{"output":"找到了夜曲"}}`,
		},
	},
}

// TestAdaptersRoundTrip checks request encoding, streamed tool calls, and the follow-up answer for all three protocols.
func TestAdaptersRoundTrip(t *testing.T) {
	for _, tc := range wireCases {
		t.Run(string(tc.protocol), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			type exchange struct{ path, auth, version, body string }
			received := make(chan exchange, 2)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				data, _ := io.ReadAll(r.Body)
				received <- exchange{r.URL.RequestURI(), r.Header.Get(tc.authHeader),
					r.Header.Get("anthropic-version"), string(data)}
				w.Header().Set("Content-Type", "text/event-stream")
				if strings.Contains(string(data), "找到了夜曲") {
					fmt.Fprint(w, strings.ReplaceAll(tc.textStream, "\n", "\r\n"))
				} else {
					fmt.Fprint(w, tc.toolStream)
				}
			}))
			defer server.Close()
			client := NewClient(Vendor{Protocol: tc.protocol, BaseURL: server.URL + "/api"}, "test-key", "test-model")
			req := Request{
				System: "挑歌",
				Messages: []Message{{Role: User, Text: "找这两首歌", Images: [][]byte{
					{0x89, 'P', 'N', 'G'}, {0xff, 0xd8, 0xff, 0x00},
				}}},
				Tools: []Tool{{Name: "search", Description: "查歌", Schema: json.RawMessage(`{"type":"object","properties":{"q":{"type":"string"}}}`)}},
			}
			var chunks []string
			appendText := func(s string) { chunks = append(chunks, s) }
			reply, err := client.Stream(ctx, req, appendText)
			if err != nil {
				t.Fatal(err)
			}
			if len(chunks) != 0 || reply.Text != "" || len(reply.ToolCalls) != 2 {
				t.Fatalf("tool turn = %+v, chunks = %v", reply, chunks)
			}
			for index, expected := range []string{`{"q":"晴天"}`, `{"q":"夜曲"}`} {
				call := reply.ToolCalls[index]
				if call.ID == "" || call.Name != "search" || string(call.Arguments) != expected {
					t.Fatalf("call %d = %+v", index, call)
				}
			}
			req.Messages = append(req.Messages, reply.AssistantMessage(),
				Message{Role: ToolResult, ToolCallID: reply.ToolCalls[0].ID, Text: `{"found":"晴天"}`},
				Message{Role: ToolResult, ToolCallID: reply.ToolCalls[1].ID, Text: "找到了夜曲"},
			)
			reply, err = client.Stream(ctx, req, appendText)
			if err != nil {
				t.Fatal(err)
			}
			if reply.Text != "找到两首歌" || !reflect.DeepEqual(chunks, []string{"找到", "两首歌"}) ||
				reply.Usage == nil || *reply.Usage != tc.wantUsage {
				t.Fatalf("answer = %+v, chunks = %v", reply, chunks)
			}
			for _, expected := range [][]string{tc.firstJSON, tc.nextJSON} {
				wire := <-received
				if wire.path != tc.path || wire.auth != tc.authValue ||
					(tc.protocol == Anthropic && wire.version != "2023-06-01") {
					t.Fatalf("path or authentication differs: %+v", wire)
				}
				for _, part := range expected {
					if !strings.Contains(wire.body, part) {
						t.Errorf("body missing %s: %s", part, wire.body)
					}
				}
			}
		})
	}
}
