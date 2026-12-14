package ai

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"unicode/utf8"
)

// FakeReply specifies text fragments and tool calls for one response.
type FakeReply struct {
	Text      []string
	ToolCalls []ToolCall
}

const (
	FakeInvalidKey          = "fake-invalid-key"
	FakeRateLimited         = "fake-rate-limited"
	FakeInsufficientBalance = "fake-insufficient-balance"
)

// NewFakeServer starts a loopback OpenAI-compatible service. Successful
// requests consume replies in order. The caller closes the server when done.
func NewFakeServer(replies ...FakeReply) *httptest.Server {
	var mu sync.Mutex
	next := 0
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		var request struct {
			Stream bool
		}
		if json.NewDecoder(r.Body).Decode(&request) != nil || !request.Stream {
			fakeError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		switch strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ") {
		case FakeInvalidKey:
			fakeError(w, http.StatusUnauthorized, "invalid_api_key")
			return
		case FakeRateLimited:
			fakeError(w, http.StatusTooManyRequests, "rate_limit_exceeded")
			return
		case FakeInsufficientBalance:
			fakeError(w, http.StatusPaymentRequired, "insufficient_balance")
			return
		}
		mu.Lock()
		if next == len(replies) {
			mu.Unlock()
			fakeError(w, http.StatusInternalServerError, "no_scripted_reply")
			return
		}
		reply := replies[next]
		next++
		mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		send := func(delta object, finish any) {
			data, _ := json.Marshal(object{"choices": []object{{
				"index": 0, "delta": delta, "finish_reason": finish,
			}}})
			fmt.Fprintf(w, "data: %s\n\n", data)
			w.(http.Flusher).Flush()
		}
		for _, text := range reply.Text {
			send(object{"content": text}, nil)
		}
		for index, call := range reply.ToolCalls {
			args := string(toolArguments(call))
			cut := len(args) / 2
			for cut > 0 && !utf8.RuneStart(args[cut]) {
				cut--
			}
			send(object{"tool_calls": []object{{"index": index, "id": call.ID, "type": "function",
				"function": object{"name": call.Name, "arguments": args[:cut]}}}}, nil)
			send(object{"tool_calls": []object{{"index": index,
				"function": object{"arguments": args[cut:]}}}}, nil)
		}
		finish := "stop"
		if len(reply.ToolCalls) > 0 {
			finish = "tool_calls"
		}
		send(object{}, finish)
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
}

func fakeError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(object{"error": object{"code": code}})
}
