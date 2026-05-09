package tokens

import (
	"encoding/json"
	"math"

	"github.com/anthropics/kiro-api-go/internal/model"
)

var externalCountTokens func(modelName string, system model.SystemMessages, messages []model.Message, tools []model.AnthropicTool) (int, bool)

func CountAllTokens(modelName string, system model.SystemMessages, messages []model.Message, tools []model.AnthropicTool) int {
	if externalCountTokens != nil {
		if n, ok := externalCountTokens(modelName, system, messages, tools); ok {
			return n
		}
	}
	return countAllTokensLocal(modelName, system, messages, tools)
}

func CountTokensText(text string) int {
	units := 0.0
	for _, r := range text {
		if isNonWesternChar(r) {
			units += 4.0
		} else {
			units += 1.0
		}
	}

	tokens := units / 4.0
	switch {
	case tokens < 100:
		tokens *= 1.5
	case tokens < 200:
		tokens *= 1.3
	case tokens < 300:
		tokens *= 1.25
	case tokens < 800:
		tokens *= 1.2
	}

	v := int(math.Max(tokens, 1))
	if v < 1 {
		return 1
	}
	return v
}

func countAllTokensLocal(modelName string, system model.SystemMessages, messages []model.Message, tools []model.AnthropicTool) int {
	_ = modelName
	total := 0
	for _, item := range system {
		total += CountTokensText(item.Text)
	}
	for _, msg := range messages {
		text, _ := model.ExtractAnyText(msg.Content)
		total += CountTokensText(text)
	}
	for _, tool := range tools {
		total += CountTokensText(tool.Name)
		total += CountTokensText(tool.Description)
		if tool.InputSchema != nil {
			if raw, err := json.Marshal(tool.InputSchema); err == nil {
				total += CountTokensText(string(raw))
			}
		}
	}
	if total < 1 {
		return 1
	}
	return total
}

func isNonWesternChar(r rune) bool {
	switch {
	case r >= '\u0000' && r <= '\u007F':
		return false
	case r >= '\u0080' && r <= '\u00FF':
		return false
	case r >= '\u0100' && r <= '\u024F':
		return false
	case r >= '\u1E00' && r <= '\u1EFF':
		return false
	case r >= '\u2C60' && r <= '\u2C7F':
		return false
	case r >= '\uA720' && r <= '\uA7FF':
		return false
	case r >= '\uAB30' && r <= '\uAB6F':
		return false
	default:
		return true
	}
}
