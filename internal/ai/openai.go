package ai

import (
	"encoding/base64"
	"encoding/json"
	"sort"
	"strings"
)

func (c *Client) openAIRequest(request Request) object {
	messages := make([]object, 0, len(request.Messages)+1)
	if request.System != "" {
		messages = append(messages, object{"role": "system", "content": request.System})
	}
	for _, message := range request.Messages {
		item := object{"role": message.Role, "content": message.Text}
		if len(message.Images) > 0 {
			parts := []object{{"type": "text", "text": message.Text}}
			if message.Text == "" {
				parts = parts[:0]
			}
			for _, image := range message.Images {
				url := "data:" + imageMIME(image) + ";base64," + base64.StdEncoding.EncodeToString(image)
				parts = append(parts, object{"type": "image_url", "image_url": object{"url": url}})
			}
			item["content"] = parts
		}
		if len(message.ToolCalls) > 0 {
			calls := make([]object, 0, len(message.ToolCalls))
			for _, call := range message.ToolCalls {
				calls = append(calls, object{"id": call.ID, "type": "function", "function": object{
					"name": call.Name, "arguments": string(toolArguments(call)),
				}})
			}
			item["tool_calls"] = calls
			if message.Text == "" {
				delete(item, "content")
			}
		}
		if message.Role == ToolResult {
			item["tool_call_id"] = message.ToolCallID
		}
		if message.reasoning != "" {
			item["reasoning_content"] = message.reasoning
		}
		if len(message.reasoningDetails) > 0 {
			item["reasoning_details"] = message.reasoningDetails
		}
		messages = append(messages, item)
	}
	body := object{"model": c.model, "stream": true, "messages": messages}
	// Some compatible endpoints reject stream_options. Read usage whenever sent.
	switch c.vendor.ID {
	case "openai", "deepseek", "dashscope", "moonshot", "doubao":
		body["stream_options"] = object{"include_usage": true}
	}
	if len(request.Tools) > 0 {
		// OpenAI's newer Chat Completions models use tools with reasoning off.
		if c.vendor.ID == "openai" &&
			(strings.HasPrefix(c.model, "gpt-5.4") || strings.HasPrefix(c.model, "gpt-5.6-terra")) {
			body["reasoning_effort"] = "none"
		}
		tools := make([]object, 0, len(request.Tools))
		for _, tool := range request.Tools {
			tools = append(tools, object{"type": "function", "function": object{
				"name": tool.Name, "description": tool.Description, "parameters": toolSchema(tool),
			}})
		}
		body["tools"] = tools
	}
	return body
}

type openAIChunk struct {
	Choices []struct {
		Index        int
		FinishReason string `json:"finish_reason"`
		Delta        struct {
			Content          string
			Reasoning        string            `json:"reasoning_content"`
			ReasoningDetails []json.RawMessage `json:"reasoning_details"`
			ToolCalls        []struct {
				Index    int
				ID       string
				Function struct {
					Name      string
					Arguments string
				}
			} `json:"tool_calls"`
		}
	}
	Usage *struct {
		Prompt     int `json:"prompt_tokens"`
		Completion int `json:"completion_tokens"`
		Total      int `json:"total_tokens"`
	}
}

type toolDelta struct {
	id, name string
	args     strings.Builder
}

func readOpenAI(stream eventStream, result *Response, emit func(string)) error {
	calls := map[int]*toolDelta{}
	var reasoning strings.Builder
	finished := false
	err := stream.read(func(_ string, data []byte) (bool, error) {
		if string(data) == "[DONE]" {
			finished = true
			return true, nil
		}
		var chunk openAIChunk
		if err := json.Unmarshal(data, &chunk); err != nil {
			return false, err
		}
		if u := chunk.Usage; u != nil {
			result.Usage = &Usage{u.Prompt, u.Completion, u.Total}
		}
		for _, choice := range chunk.Choices {
			if choice.Index != 0 {
				continue
			}
			if choice.FinishReason == "error" {
				return false, &Error{Kind: Other, StatusCode: stream.status}
			}
			finished = finished || choice.FinishReason != ""
			emit(choice.Delta.Content)
			reasoning.WriteString(choice.Delta.Reasoning)
			result.reasoningDetails = append(result.reasoningDetails, choice.Delta.ReasoningDetails...)
			for _, fragment := range choice.Delta.ToolCalls {
				call := calls[fragment.Index]
				if call == nil {
					call = &toolDelta{}
					calls[fragment.Index] = call
				}
				if fragment.ID != "" {
					call.id = fragment.ID
				}
				call.name += fragment.Function.Name
				call.args.WriteString(fragment.Function.Arguments)
			}
		}
		return false, nil
	})
	if err != nil {
		return err
	}
	if !finished {
		return errIncomplete
	}

	indices := make([]int, 0, len(calls))
	for index := range calls {
		indices = append(indices, index)
	}
	sort.Ints(indices)
	for _, index := range indices {
		call := calls[index]
		args := toolArguments(ToolCall{Arguments: json.RawMessage(call.args.String())})
		if !json.Valid(args) {
			return errIncomplete
		}
		result.ToolCalls = append(result.ToolCalls, ToolCall{call.id, call.name, args})
	}
	result.reasoning = reasoning.String()
	return nil
}
