package ai

import (
	"bytes"
	"encoding/json"
	"strconv"
)

type geminiCall struct {
	ID   string          `json:"id,omitempty"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args,omitempty"`
}

type geminiPart struct {
	clientCallID     string
	Text             *string       `json:"text,omitempty"`
	Thought          bool          `json:"thought,omitempty"`
	ThoughtSignature string        `json:"thoughtSignature,omitempty"`
	FunctionCall     *geminiCall   `json:"functionCall,omitempty"`
	InlineData       *geminiImage  `json:"inlineData,omitempty"`
	FunctionResponse *geminiResult `json:"functionResponse,omitempty"`
}

type geminiImage struct {
	MIMEType string `json:"mimeType"`
	Data     []byte `json:"data"`
}

type geminiResult struct {
	ID       string          `json:"id,omitempty"`
	Name     string          `json:"name"`
	Response json.RawMessage `json:"response"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

func geminiRequest(request Request) object {
	var contents []geminiContent
	type callRef struct{ id, name string }
	calls := map[string]callRef{}
	for _, message := range request.Messages {
		if message.Role == ToolResult {
			ref := calls[message.ToolCallID]
			if ref.name == "" {
				ref = callRef{message.ToolCallID, message.ToolCallID}
			}
			output := bytes.TrimSpace([]byte(message.Text))
			if len(output) == 0 || output[0] != '{' || !json.Valid(output) {
				output, _ = json.Marshal(object{"output": message.Text})
			}
			part := geminiPart{FunctionResponse: &geminiResult{ref.id, ref.name, output}}
			// Parallel results belong to the same user turn, in call order.
			if len(contents) > 0 && len(contents[len(contents)-1].Parts) > 0 && contents[len(contents)-1].Parts[0].FunctionResponse != nil {
				last := &contents[len(contents)-1]
				last.Parts = append(last.Parts, part)
			} else {
				contents = append(contents, geminiContent{"user", []geminiPart{part}})
			}
			continue
		}

		role := "user"
		if message.Role == Assistant {
			role = "model"
		}
		parts := message.geminiParts
		if len(parts) == 0 {
			if message.Text != "" {
				parts = append(parts, geminiPart{Text: &message.Text})
			}
			for _, image := range message.Images {
				parts = append(parts, geminiPart{InlineData: &geminiImage{imageMIME(image), image}})
			}
			for _, call := range message.ToolCalls {
				parts = append(parts, geminiPart{FunctionCall: &geminiCall{call.ID, call.Name, toolArguments(call)}})
			}
		}
		for _, part := range parts {
			if call := part.FunctionCall; call != nil {
				id := call.ID
				if part.clientCallID != "" {
					id = part.clientCallID
				}
				calls[id] = callRef{call.ID, call.Name}
			}
		}
		contents = append(contents, geminiContent{role, parts})
	}
	body := object{"contents": contents}
	if request.System != "" {
		body["systemInstruction"] = geminiContent{Parts: []geminiPart{{Text: &request.System}}}
	}
	if len(request.Tools) > 0 {
		declarations := make([]object, 0, len(request.Tools))
		for _, tool := range request.Tools {
			declarations = append(declarations, object{
				"name": tool.Name, "description": tool.Description, "parametersJsonSchema": toolSchema(tool),
			})
		}
		body["tools"] = []object{{"functionDeclarations": declarations}}
	}
	return body
}

type geminiChunk struct {
	Candidates []struct {
		Index        int
		Content      geminiContent
		FinishReason string
	}
	PromptFeedback struct {
		BlockReason string
	}
	Usage *struct {
		PromptTokenCount     int
		CandidatesTokenCount int
		TotalTokenCount      int
	} `json:"usageMetadata"`
}

func readGemini(stream eventStream, result *Response, emit func(string)) error {
	finished := false
	err := stream.read(func(_ string, data []byte) (bool, error) {
		var chunk geminiChunk
		if err := json.Unmarshal(data, &chunk); err != nil {
			return false, err
		}
		if chunk.PromptFeedback.BlockReason != "" {
			return false, &Error{Kind: Other, StatusCode: stream.status}
		}
		if u := chunk.Usage; u != nil {
			result.Usage = &Usage{u.PromptTokenCount, u.CandidatesTokenCount, u.TotalTokenCount}
		}
		for _, candidate := range chunk.Candidates {
			if candidate.Index != 0 {
				continue
			}
			// GenerateContent sends complete args objects, one per functionCall part.
			for _, part := range candidate.Content.Parts {
				if !part.Thought && part.Text != nil {
					emit(*part.Text)
				}
				if call := part.FunctionCall; call != nil {
					id := call.ID
					if id == "" {
						id = "gemini-call-" + strconv.Itoa(len(result.ToolCalls)+1)
					}
					result.ToolCalls = append(result.ToolCalls, ToolCall{id, call.Name, toolArguments(ToolCall{Arguments: call.Args})})
					part.clientCallID = id
				}
				result.geminiParts = append(result.geminiParts, part)
			}
			switch candidate.FinishReason {
			case "", "FINISH_REASON_UNSPECIFIED":
			case "STOP", "MAX_TOKENS":
				finished = true
			default:
				return false, &Error{Kind: Other, StatusCode: stream.status}
			}
		}
		return false, nil
	})
	if err == nil && !finished {
		return errIncomplete
	}
	return err
}
