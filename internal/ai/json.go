package ai

import (
	"encoding/json"
	"errors"
	"strings"
)

// ParseJSON reads a bare JSON value, a fenced JSON block, or the first JSON
// object or array embedded in prose. Decode errors omit the model's text.
func ParseJSON(text string, dst any) error {
	text = strings.TrimSpace(text)
	if json.Valid([]byte(text)) {
		return decodeJSON([]byte(text), dst)
	}
	// Prefer fenced JSON when prose also contains an example or a placeholder.
	lines := strings.Split(text, "\n")
	var fence int
	for index, line := range lines {
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "```json":
			fence = index + 1
		case "```":
			if fence != 0 {
				data := []byte(strings.Join(lines[fence:index], "\n"))
				if json.Valid(data) {
					return decodeJSON(data, dst)
				}
				fence = 0
			}
		}
	}
	for index := strings.IndexAny(text, "{["); index >= 0; index = strings.IndexAny(text, "{[") {
		var data json.RawMessage
		if json.NewDecoder(strings.NewReader(text[index:])).Decode(&data) == nil {
			return decodeJSON(data, dst)
		}
		text = text[index+1:]
	}
	return errors.New("AI 回复中没有可解析的 JSON。")
}

func decodeJSON(data []byte, dst any) error {
	if json.Unmarshal(data, dst) != nil {
		return errors.New("AI 回复的 JSON 与所需格式不符。")
	}
	return nil
}
