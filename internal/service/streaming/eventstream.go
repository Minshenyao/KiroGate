package streaming

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"strings"
)

const (
	preludeSize    = 12
	minMessageSize = 16
	maxMessageSize = 16 * 1024 * 1024
)

type EventFrame struct {
	MessageType   string
	EventType     string
	ExceptionType string
	ErrorCode     string
	Payload       []byte
}

type assistantResponseEvent struct {
	Content string `json:"content"`
}

type contextUsageEvent struct {
	ContextUsagePercentage float64 `json:"contextUsagePercentage"`
}

type toolUseEvent struct {
	Name      string `json:"name"`
	ToolUseID string `json:"toolUseId"`
	Input     string `json:"input"`
	Stop      bool   `json:"stop"`
}

type EventStreamDecoder struct {
	buffer []byte
}

func NewEventStreamDecoder() *EventStreamDecoder {
	return &EventStreamDecoder{}
}

func (d *EventStreamDecoder) Feed(data []byte) {
	d.buffer = append(d.buffer, data...)
}

func (d *EventStreamDecoder) NextFrame() (*EventFrame, bool, error) {
	frame, consumed, err := parseEventFrame(d.buffer)
	if err != nil {
		return nil, false, err
	}
	if frame == nil {
		return nil, false, nil
	}
	d.buffer = d.buffer[consumed:]
	return frame, true, nil
}

func ParseEventStream(data []byte) ([]EventFrame, error) {
	var frames []EventFrame
	decoder := NewEventStreamDecoder()
	decoder.Feed(data)

	for {
		frame, ok, err := decoder.NextFrame()
		if err != nil {
			return nil, err
		}
		if !ok {
			if len(decoder.buffer) > 0 {
				return nil, fmt.Errorf("响应体不是完整的 event-stream")
			}
			break
		}
		frames = append(frames, *frame)
	}

	return frames, nil
}

func parseEventFrame(data []byte) (*EventFrame, int, error) {
	if len(data) < preludeSize {
		return nil, 0, nil
	}

	totalLength := int(binary.BigEndian.Uint32(data[0:4]))
	headerLength := int(binary.BigEndian.Uint32(data[4:8]))
	preludeCRC := binary.BigEndian.Uint32(data[8:12])

	if totalLength < minMessageSize || totalLength > maxMessageSize {
		return nil, 0, fmt.Errorf("非法 event-stream 帧长度: %d", totalLength)
	}
	if len(data) < totalLength {
		return nil, 0, nil
	}

	actualPreludeCRC := crc32.ChecksumIEEE(data[0:8])
	if actualPreludeCRC != preludeCRC {
		return nil, 0, fmt.Errorf("event-stream prelude CRC 校验失败")
	}

	messageCRC := binary.BigEndian.Uint32(data[totalLength-4 : totalLength])
	actualMessageCRC := crc32.ChecksumIEEE(data[:totalLength-4])
	if actualMessageCRC != messageCRC {
		return nil, 0, fmt.Errorf("event-stream message CRC 校验失败")
	}

	headersStart := preludeSize
	headersEnd := headersStart + headerLength
	if headersEnd > totalLength-4 {
		return nil, 0, fmt.Errorf("event-stream 头部越界")
	}

	headers, err := parseHeaders(data[headersStart:headersEnd])
	if err != nil {
		return nil, 0, err
	}

	frame := &EventFrame{
		MessageType:   headers[":message-type"],
		EventType:     headers[":event-type"],
		ExceptionType: headers[":exception-type"],
		ErrorCode:     headers[":error-code"],
		Payload:       append([]byte(nil), data[headersEnd:totalLength-4]...),
	}
	return frame, totalLength, nil
}

func parseHeaders(data []byte) (map[string]string, error) {
	headers := make(map[string]string)
	offset := 0

	for offset < len(data) {
		nameLen := int(data[offset])
		offset++
		if nameLen <= 0 || offset+nameLen > len(data) {
			return nil, fmt.Errorf("event-stream 头部名称解析失败")
		}

		name := string(data[offset : offset+nameLen])
		offset += nameLen
		if offset >= len(data) {
			return nil, fmt.Errorf("event-stream 头部值类型缺失")
		}

		valueType := data[offset]
		offset++

		switch valueType {
		case 0:
			headers[name] = "true"
		case 1:
			headers[name] = "false"
		case 2:
			offset += 1
		case 3:
			offset += 2
		case 4:
			offset += 4
		case 5, 8:
			offset += 8
		case 6:
			if offset+2 > len(data) {
				return nil, fmt.Errorf("event-stream byte-array 头部长度不足")
			}
			l := int(binary.BigEndian.Uint16(data[offset : offset+2]))
			offset += 2 + l
		case 7:
			if offset+2 > len(data) {
				return nil, fmt.Errorf("event-stream string 头部长度不足")
			}
			l := int(binary.BigEndian.Uint16(data[offset : offset+2]))
			offset += 2
			if offset+l > len(data) {
				return nil, fmt.Errorf("event-stream string 头部内容不足")
			}
			headers[name] = string(data[offset : offset+l])
			offset += l
		case 9:
			offset += 16
		default:
			return nil, fmt.Errorf("不支持的 event-stream 头部值类型: %d", valueType)
		}

		if offset > len(data) {
			return nil, fmt.Errorf("event-stream 头部越界")
		}
	}

	return headers, nil
}

func BuildAnthropicResponse(body []byte, req *MessagesRequest, estimatedInputTokens int, toolNameMap map[string]string, cacheCreation, cacheRead int) (*AnthropicResponse, error) {
	frames, err := ParseEventStream(body)
	if err != nil {
		return nil, err
	}

	var textBuilder strings.Builder
	toolInputs := map[string]string{}
	var toolParts []ResponsePart
	stopReason := "end_turn"
	finalInputTokens := estimatedInputTokens

	for _, frame := range frames {
		switch frame.MessageType {
		case "event":
			switch frame.EventType {
			case "assistantResponseEvent":
				var ev assistantResponseEvent
				if err := json.Unmarshal(frame.Payload, &ev); err == nil {
					textBuilder.WriteString(ev.Content)
				}
			case "contextUsageEvent":
				var ev contextUsageEvent
				if err := json.Unmarshal(frame.Payload, &ev); err == nil && ev.ContextUsagePercentage > 0 {
					finalInputTokens = int(float64(ContextWindowSize(req.Model)) * ev.ContextUsagePercentage / 100.0)
					if ev.ContextUsagePercentage >= 100.0 {
						stopReason = "model_context_window_exceeded"
					}
				}
			case "toolUseEvent":
				var ev toolUseEvent
				if err := json.Unmarshal(frame.Payload, &ev); err == nil {
					toolInputs[ev.ToolUseID] += ev.Input
					if ev.Stop {
						stopReason = "tool_use"
						name := ev.Name
						if original, ok := toolNameMap[ev.Name]; ok {
							name = original
						}
						var input any = map[string]any{}
						if strings.TrimSpace(toolInputs[ev.ToolUseID]) != "" {
							var obj any
							if json.Unmarshal([]byte(toolInputs[ev.ToolUseID]), &obj) == nil {
								input = obj
							}
						}
						toolParts = append(toolParts, ResponsePart{
							Type:  "tool_use",
							ID:    ev.ToolUseID,
							Name:  name,
							Input: input,
						})
					}
				}
			}
		case "exception":
			if frame.ExceptionType == "ContentLengthExceededException" {
				stopReason = "max_tokens"
			}
		case "error":
			logger.Warn("收到上游 error 帧，忽略并继续处理", "code", frame.ErrorCode, "payload", string(frame.Payload))
		}
	}

	text := textBuilder.String()
	contentParts := make([]ResponsePart, 0, 2+len(toolParts))
	if req != nil && req.Thinking != nil && req.Thinking.IsEnabled() {
		thinking, remaining := extractThinkingFromCompleteText(text)
		if thinking != "" {
			contentParts = append(contentParts, ResponsePart{
				Type:     "thinking",
				Thinking: thinking,
			})
		}
		if remaining != "" {
			contentParts = append(contentParts, ResponsePart{
				Type: "text",
				Text: remaining,
			})
		}
	} else if text != "" {
		contentParts = append(contentParts, ResponsePart{
			Type: "text",
			Text: text,
		})
	}
	contentParts = append(contentParts, toolParts...)

	resp := &AnthropicResponse{
		ID:           newMessageID(),
		Type:         "message",
		Role:         "assistant",
		Content:      contentParts,
		Model:        req.Model,
		StopReason:   stopReason,
		StopSequence: nil,
		Usage: Usage{
			InputTokens:              max(finalInputTokens, 1),
			OutputTokens:             max(estimateOutputTokens(contentParts), 1),
			CacheCreationInputTokens: cacheCreation,
			CacheReadInputTokens:     cacheRead,
		},
	}

	return resp, nil
}

func extractThinkingFromCompleteText(text string) (string, string) {
	startPos := findRealThinkingStartTag(text)
	if startPos < 0 {
		return "", text
	}

	before := text[:startPos]
	afterOpen := text[startPos+len("<thinking>"):]

	var thinkingRaw, textAfter string
	if endPos := findRealThinkingEndTagWithSuffix(afterOpen); endPos >= 0 {
		thinkingRaw = afterOpen[:endPos]
		textAfter = afterOpen[endPos+len("</thinking>\n\n"):]
	} else if endPos := findRealThinkingEndTagAtBufferEnd(afterOpen); endPos >= 0 {
		thinkingRaw = afterOpen[:endPos]
		textAfter = strings.TrimLeft(afterOpen[endPos+len("</thinking>"):], " \t\n\r")
	} else {
		return "", text
	}

	thinkingContent := strings.TrimPrefix(thinkingRaw, "\n")

	var remaining strings.Builder
	if strings.TrimSpace(before) != "" {
		remaining.WriteString(before)
	}
	remaining.WriteString(textAfter)

	if thinkingContent == "" {
		return "", remaining.String()
	}
	return thinkingContent, remaining.String()
}

func estimateOutputTokens(parts []ResponsePart) int {
	total := 0
	for _, part := range parts {
		if part.Text != "" {
			total += CountTokensText(part.Text)
		}
		if part.Thinking != "" {
			total += CountTokensText(part.Thinking)
		}
		if part.Type == "tool_use" && part.Input != nil {
			if raw, err := json.Marshal(part.Input); err == nil {
				total += CountTokensText(string(raw))
			}
		}
	}
	if total < 1 {
		return 1
	}
	return total
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
