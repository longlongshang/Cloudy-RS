package ai

import (
	"encoding/json"
	"strings"
)

func (c *Client) anthropicRequest(request Request) object {
	var messages []object
	add := func(role Role, blocks []object) {
		if len(messages) > 0 && messages[len(messages)-1]["role"] == role {
			last := messages[len(messages)-1]
			last["content"] = append(last["content"].([]object), blocks...)
			return
		}
		messages = append(messages, object{"role": role, "content": blocks})
	}
	for _, message := range request.Messages {
		if message.Role == ToolResult {
			add(User, []object{{"type": "tool_result", "tool_use_id": message.ToolCallID, "content": message.Text}})
			continue
		}
		if len(message.anthropicBlocks) > 0 {
			add(Assistant, message.anthropicBlocks)
			continue
		}
		var blocks []object
		if message.Text != "" {
			blocks = append(blocks, object{"type": "text", "text": message.Text})
		}
		for _, image := range message.Images {
			blocks = append(blocks, object{"type": "image", "source": object{
				"type": "base64", "media_type": imageMIME(image), "data": image,
			}})
		}
		for _, call := range message.ToolCalls {
			blocks = append(blocks, object{"type": "tool_use", "id": call.ID,
				"name": call.Name, "input": toolArguments(call)})
		}
		add(message.Role, blocks)
	}
	body := object{"model": c.model, "max_tokens": 8192, "stream": true, "messages": messages}
	if request.System != "" {
		body["system"] = request.System
	}
	if len(request.Tools) > 0 {
		tools := make([]object, 0, len(request.Tools))
		for _, tool := range request.Tools {
			tools = append(tools, object{"name": tool.Name, "description": tool.Description, "input_schema": toolSchema(tool)})
		}
		body["tools"] = tools
	}
	return body
}

type anthropicUsage struct {
	Input         *int `json:"input_tokens"`
	Output        *int `json:"output_tokens"`
	CacheRead     *int `json:"cache_read_input_tokens"`
	CacheCreation *int `json:"cache_creation_input_tokens"`
}

type anthropicEvent struct {
	Type    string
	Index   int
	Message struct {
		Usage *anthropicUsage
	}
	Usage *anthropicUsage
	Block struct {
		Type      string
		Text      string
		ID        string
		Name      string
		Input     json.RawMessage
		Thinking  string
		Signature string
		Data      string
	} `json:"content_block"`
	Delta struct {
		Type        string
		Text        string
		PartialJSON string `json:"partial_json"`
		Thinking    string
		Signature   string
	}
}

func readAnthropic(stream eventStream, result *Response, emit func(string)) error {
	type block struct {
		kind      string
		call      ToolCall
		content   strings.Builder
		signature string
		data      string
	}
	blocks := map[int]*block{}
	var input, output, cacheRead, cacheCreation int
	finished := false
	err := stream.read(func(kind string, data []byte) (bool, error) {
		var event anthropicEvent
		if err := json.Unmarshal(data, &event); err != nil {
			return false, err
		}
		if kind == "" {
			kind = event.Type
		}
		u := event.Usage
		if kind == "message_start" {
			u = event.Message.Usage
		}
		if u != nil {
			// Delta usage is cumulative and can omit fields already sent at start.
			for _, count := range []struct{ target, source *int }{
				{&input, u.Input}, {&output, u.Output}, {&cacheRead, u.CacheRead}, {&cacheCreation, u.CacheCreation},
			} {
				if count.source != nil {
					*count.target = *count.source
				}
			}
			totalInput := input + cacheRead + cacheCreation
			result.Usage = &Usage{totalInput, output, totalInput + output}
		}
		switch kind {
		case "content_block_start":
			b := &block{kind: event.Block.Type}
			switch event.Block.Type {
			case "text":
				b.content.WriteString(event.Block.Text)
				emit(event.Block.Text)
			case "tool_use":
				b.call = ToolCall{event.Block.ID, event.Block.Name, event.Block.Input}
			case "thinking":
				b.content.WriteString(event.Block.Thinking)
				b.signature = event.Block.Signature
			case "redacted_thinking":
				b.data = event.Block.Data
			}
			blocks[event.Index] = b
		case "content_block_delta":
			b := blocks[event.Index]
			if b == nil {
				return false, errIncomplete
			}
			switch event.Delta.Type {
			case "text_delta":
				b.content.WriteString(event.Delta.Text)
				emit(event.Delta.Text)
			case "input_json_delta":
				b.content.WriteString(event.Delta.PartialJSON)
			case "thinking_delta":
				b.content.WriteString(event.Delta.Thinking)
			case "signature_delta":
				b.signature += event.Delta.Signature
			}
		case "content_block_stop":
			b := blocks[event.Index]
			if b == nil {
				return false, errIncomplete
			}
			var content object
			switch b.kind {
			case "text":
				content = object{"type": "text", "text": b.content.String()}
			case "tool_use":
				if b.content.Len() != 0 {
					b.call.Arguments = json.RawMessage(b.content.String())
				}
				b.call.Arguments = toolArguments(b.call)
				if !json.Valid(b.call.Arguments) {
					return false, errIncomplete
				}
				result.ToolCalls = append(result.ToolCalls, b.call)
				content = object{"type": "tool_use", "id": b.call.ID, "name": b.call.Name, "input": b.call.Arguments}
			case "thinking":
				content = object{"type": "thinking", "thinking": b.content.String(), "signature": b.signature}
			case "redacted_thinking":
				content = object{"type": "redacted_thinking", "data": b.data}
			}
			if content != nil {
				result.anthropicBlocks = append(result.anthropicBlocks, content)
			}
			delete(blocks, event.Index)
		case "message_stop":
			finished = true
			return true, nil
		}
		return false, nil
	})
	if err == nil && (!finished || len(blocks) != 0) {
		return errIncomplete
	}
	return err
}
