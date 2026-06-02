package streaming

import (
	"encoding/json"
	"sort"
	"strings"
)

type streamSSEEvent struct {
	Event string
	Data  any
}

type streamProcessor struct {
	messageID          string
	model              string
	estimatedInput     int
	actualInput        int
	outputTokens       int
	stopReason         string
	nextBlockIndex     int
	textBlockIndex     int
	textBlockOpen      bool
	thinkingBlockIndex int
	thinkingBlockOpen  bool
	thinkingSeen       bool
	thinkingExtracted  bool
	inThinking         bool
	stripThinkNewline  bool
	pending            string
	toolBlockIndices   map[string]int
	toolBlockOpen      map[string]bool
	toolNameMap        map[string]string
	hasToolUse         bool
	hasNonThinking     bool
	cacheCreation      int
	cacheRead          int
}

func newStreamProcessor(model string, estimatedInput int, toolNameMap map[string]string, cacheCreation, cacheRead int) *streamProcessor {
	return &streamProcessor{
		messageID:          newMessageID(),
		model:              model,
		estimatedInput:     estimatedInput,
		actualInput:        estimatedInput,
		stopReason:         "end_turn",
		nextBlockIndex:     0,
		textBlockIndex:     -1,
		thinkingBlockIndex: -1,
		toolBlockIndices:   map[string]int{},
		toolBlockOpen:      map[string]bool{},
		toolNameMap:        toolNameMap,
		cacheCreation:      cacheCreation,
		cacheRead:          cacheRead,
	}
}

func (p *streamProcessor) initialEvents() []streamSSEEvent {
	return []streamSSEEvent{
		{
			Event: "message_start",
			Data: map[string]any{
				"type": "message_start",
				"message": map[string]any{
					"id":            p.messageID,
					"type":          "message",
					"role":          "assistant",
					"content":       []any{},
					"model":         p.model,
					"stop_reason":   nil,
					"stop_sequence": nil,
					"usage": map[string]any{
						"input_tokens":                p.estimatedInput,
						"output_tokens":               0,
						"cache_creation_input_tokens": p.cacheCreation,
						"cache_read_input_tokens":     p.cacheRead,
					},
				},
			},
		},
	}
}

func (p *streamProcessor) nextIndex() int {
	idx := p.nextBlockIndex
	p.nextBlockIndex++
	return idx
}

func (p *streamProcessor) ensureTextBlock() []streamSSEEvent {
	if p.textBlockOpen {
		return nil
	}
	if p.textBlockIndex < 0 {
		p.textBlockIndex = p.nextIndex()
	}
	p.textBlockOpen = true
	p.hasNonThinking = true
	return []streamSSEEvent{
		{
			Event: "content_block_start",
			Data: map[string]any{
				"type":  "content_block_start",
				"index": p.textBlockIndex,
				"content_block": map[string]any{
					"type": "text",
					"text": "",
				},
			},
		},
	}
}

func (p *streamProcessor) emitTextDelta(text string) []streamSSEEvent {
	if text == "" {
		return nil
	}
	p.outputTokens += estimateTokens(text)
	events := p.ensureTextBlock()
	events = append(events, streamSSEEvent{
		Event: "content_block_delta",
		Data: map[string]any{
			"type":  "content_block_delta",
			"index": p.textBlockIndex,
			"delta": map[string]any{
				"type": "text_delta",
				"text": text,
			},
		},
	})
	return events
}

func (p *streamProcessor) closeTextBlock() []streamSSEEvent {
	if !p.textBlockOpen {
		return nil
	}
	p.textBlockOpen = false
	return []streamSSEEvent{
		{
			Event: "content_block_stop",
			Data: map[string]any{
				"type":  "content_block_stop",
				"index": p.textBlockIndex,
			},
		},
	}
}

func (p *streamProcessor) ensureThinkingBlock() []streamSSEEvent {
	if p.thinkingBlockOpen {
		return nil
	}
	if p.thinkingBlockIndex < 0 {
		p.thinkingBlockIndex = p.nextIndex()
	}
	p.thinkingBlockOpen = true
	p.thinkingSeen = true
	return []streamSSEEvent{
		{
			Event: "content_block_start",
			Data: map[string]any{
				"type":  "content_block_start",
				"index": p.thinkingBlockIndex,
				"content_block": map[string]any{
					"type":     "thinking",
					"thinking": "",
				},
			},
		},
	}
}

func (p *streamProcessor) emitThinkingDelta(thinking string) []streamSSEEvent {
	if thinking == "" || !p.thinkingBlockOpen {
		return nil
	}
	p.outputTokens += estimateTokens(thinking)
	return []streamSSEEvent{
		{
			Event: "content_block_delta",
			Data: map[string]any{
				"type":  "content_block_delta",
				"index": p.thinkingBlockIndex,
				"delta": map[string]any{
					"type":     "thinking_delta",
					"thinking": thinking,
				},
			},
		},
	}
}

func (p *streamProcessor) closeThinkingBlock() []streamSSEEvent {
	if !p.thinkingBlockOpen {
		return nil
	}
	p.thinkingBlockOpen = false
	return []streamSSEEvent{
		{
			Event: "content_block_delta",
			Data: map[string]any{
				"type":  "content_block_delta",
				"index": p.thinkingBlockIndex,
				"delta": map[string]any{
					"type":     "thinking_delta",
					"thinking": "",
				},
			},
		},
		{
			Event: "content_block_stop",
			Data: map[string]any{
				"type":  "content_block_stop",
				"index": p.thinkingBlockIndex,
			},
		},
	}
}

func (p *streamProcessor) ensureToolBlock(toolID, toolName string) []streamSSEEvent {
	var events []streamSSEEvent
	events = append(events, p.closeTextBlock()...)

	idx, ok := p.toolBlockIndices[toolID]
	if !ok {
		idx = p.nextIndex()
		p.toolBlockIndices[toolID] = idx
	}
	if p.toolBlockOpen[toolID] {
		return events
	}

	p.toolBlockOpen[toolID] = true
	p.hasToolUse = true
	p.hasNonThinking = true
	events = append(events, streamSSEEvent{
		Event: "content_block_start",
		Data: map[string]any{
			"type":  "content_block_start",
			"index": idx,
			"content_block": map[string]any{
				"type":  "tool_use",
				"id":    toolID,
				"name":  toolName,
				"input": map[string]any{},
			},
		},
	})
	return events
}

func (p *streamProcessor) emitToolDelta(toolID, partial string) []streamSSEEvent {
	if partial == "" {
		return nil
	}
	idx := p.toolBlockIndices[toolID]
	p.outputTokens += (len(partial) + 3) / 4
	return []streamSSEEvent{
		{
			Event: "content_block_delta",
			Data: map[string]any{
				"type":  "content_block_delta",
				"index": idx,
				"delta": map[string]any{
					"type":         "input_json_delta",
					"partial_json": partial,
				},
			},
		},
	}
}

func (p *streamProcessor) closeToolBlock(toolID string) []streamSSEEvent {
	if !p.toolBlockOpen[toolID] {
		return nil
	}
	p.toolBlockOpen[toolID] = false
	return []streamSSEEvent{
		{
			Event: "content_block_stop",
			Data: map[string]any{
				"type":  "content_block_stop",
				"index": p.toolBlockIndices[toolID],
			},
		},
	}
}

func (p *streamProcessor) processAssistantContent(content string) []streamSSEEvent {
	var events []streamSSEEvent
	if content == "" {
		return events
	}
	p.pending += content

	for {
		if p.inThinking {
			if p.stripThinkNewline {
				if strings.HasPrefix(p.pending, "\n") {
					p.pending = p.pending[1:]
					p.stripThinkNewline = false
				} else if p.pending != "" {
					p.stripThinkNewline = false
				}
			}

			if idx := findRealThinkingEndTagWithSuffix(p.pending); idx >= 0 {
				events = append(events, p.emitThinkingDelta(p.pending[:idx])...)
				events = append(events, p.closeThinkingBlock()...)
				p.pending = p.pending[idx+len(thinkingEndTag):]
				p.inThinking = false
				p.thinkingExtracted = true
				continue
			}

			flush, remain := safeFlushPrefix(p.pending, thinkingEndTag)
			if flush != "" {
				events = append(events, p.emitThinkingDelta(flush)...)
				p.pending = remain
			}
			break
		}

		if !p.thinkingExtracted {
			if idx := findRealThinkingStartTag(p.pending); idx >= 0 {
				before := p.pending[:idx]
				if strings.TrimSpace(before) != "" {
					events = append(events, p.emitTextDelta(before)...)
				}
				p.pending = p.pending[idx+len(thinkingStartTag):]
				p.inThinking = true
				p.stripThinkNewline = true
				events = append(events, p.ensureThinkingBlock()...)
				continue
			}

			flush, remain := safeFlushPrefix(p.pending, thinkingStartTag)
			if flush != "" {
				if strings.TrimSpace(flush) != "" {
					events = append(events, p.emitTextDelta(flush)...)
					p.pending = remain
				}
			}
			break
		}

		if p.pending != "" {
			events = append(events, p.emitTextDelta(p.pending)...)
			p.pending = ""
		}
		break
	}

	return events
}

func (p *streamProcessor) finalizeThinkingForTool() []streamSSEEvent {
	var events []streamSSEEvent
	if !p.inThinking {
		return events
	}

	if idx := findRealThinkingEndTagAtBufferEnd(p.pending); idx >= 0 {
		events = append(events, p.emitThinkingDelta(p.pending[:idx])...)
		events = append(events, p.closeThinkingBlock()...)
		p.pending = ""
		p.inThinking = false
		p.thinkingExtracted = true
		return events
	}

	if p.pending != "" {
		events = append(events, p.emitThinkingDelta(p.pending)...)
		p.pending = ""
	}
	events = append(events, p.closeThinkingBlock()...)
	p.inThinking = false
	p.thinkingExtracted = true
	return events
}

func (p *streamProcessor) processToolUse(ev toolUseEvent) []streamSSEEvent {
	var events []streamSSEEvent
	events = append(events, p.finalizeThinkingForTool()...)

	if !p.inThinking && !p.thinkingExtracted && p.pending != "" {
		events = append(events, p.emitTextDelta(p.pending)...)
		p.pending = ""
	}

	toolName := ev.Name
	if original, ok := p.toolNameMap[ev.Name]; ok {
		toolName = original
	}
	events = append(events, p.ensureToolBlock(ev.ToolUseID, toolName)...)
	events = append(events, p.emitToolDelta(ev.ToolUseID, ev.Input)...)
	if ev.Stop {
		events = append(events, p.closeToolBlock(ev.ToolUseID)...)
		p.stopReason = "tool_use"
	}
	return events
}

func (p *streamProcessor) processFrame(frame EventFrame) []streamSSEEvent {
	switch frame.MessageType {
	case "event":
		switch frame.EventType {
		case "assistantResponseEvent":
			var ev assistantResponseEvent
			if json.Unmarshal(frame.Payload, &ev) == nil {
				return p.processAssistantContent(ev.Content)
			}
		case "toolUseEvent":
			var ev toolUseEvent
			if json.Unmarshal(frame.Payload, &ev) == nil {
				return p.processToolUse(ev)
			}
		case "contextUsageEvent":
			var ev contextUsageEvent
			if json.Unmarshal(frame.Payload, &ev) == nil && ev.ContextUsagePercentage > 0 {
				p.actualInput = int(float64(ContextWindowSize(p.model)) * ev.ContextUsagePercentage / 100.0)
				if ev.ContextUsagePercentage >= 100.0 {
					p.stopReason = "model_context_window_exceeded"
				}
			}
		}
	case "exception":
		if frame.ExceptionType == "ContentLengthExceededException" {
			p.stopReason = "max_tokens"
		}
	}
	return nil
}

func (p *streamProcessor) finalEvents() []streamSSEEvent {
	var events []streamSSEEvent

	if p.inThinking {
		if idx := findRealThinkingEndTagAtBufferEnd(p.pending); idx >= 0 {
			events = append(events, p.emitThinkingDelta(p.pending[:idx])...)
		} else if p.pending != "" {
			events = append(events, p.emitThinkingDelta(p.pending)...)
		}
		p.pending = ""
		events = append(events, p.closeThinkingBlock()...)
		p.inThinking = false
		p.thinkingExtracted = true
	} else if p.pending != "" {
		events = append(events, p.emitTextDelta(p.pending)...)
		p.pending = ""
	}

	if p.thinkingSeen && !p.hasNonThinking && !p.hasToolUse {
		p.stopReason = "max_tokens"
		events = append(events, p.emitTextDelta(" ")...)
	}

	events = append(events, p.closeTextBlock()...)
	openToolIDs := make([]string, 0, len(p.toolBlockOpen))
	for toolID, open := range p.toolBlockOpen {
		if open {
			openToolIDs = append(openToolIDs, toolID)
		}
	}
	sort.Slice(openToolIDs, func(i, j int) bool {
		return p.toolBlockIndices[openToolIDs[i]] < p.toolBlockIndices[openToolIDs[j]]
	})
	for _, toolID := range openToolIDs {
		events = append(events, p.closeToolBlock(toolID)...)
	}

	stopReason := p.stopReason
	if stopReason == "" {
		if p.hasToolUse {
			stopReason = "tool_use"
		} else {
			stopReason = "end_turn"
		}
	}

	events = append(events,
		streamSSEEvent{
			Event: "message_delta",
			Data: map[string]any{
				"type": "message_delta",
				"delta": map[string]any{
					"stop_reason":   stopReason,
					"stop_sequence": nil,
				},
				"usage": map[string]any{
					"input_tokens":                max(p.actualInput, 1),
					"output_tokens":               max(p.outputTokens, 1),
					"cache_creation_input_tokens": p.cacheCreation,
					"cache_read_input_tokens":     p.cacheRead,
				},
			},
		},
		streamSSEEvent{
			Event: "message_stop",
			Data: map[string]any{
				"type": "message_stop",
			},
		},
	)

	return events
}
