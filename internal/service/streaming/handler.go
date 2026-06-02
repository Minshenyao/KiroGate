package streaming

import (
	"fmt"
	"io"
	"net/http"
	"time"
)

func handleMessagesStream(w http.ResponseWriter, r *http.Request, provider *Provider, req MessagesRequest, cacheCreation, cacheRead int) {
	conv, err := ConvertMessagesRequest(&req)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}

	inputTokens := CountAllTokens(req.Model, req.System, req.Messages, req.Tools)
	resp, err := provider.CallMessagesStream(r.Context(), conv.Request, conv.MappedModel)
	if err != nil {
		var upstreamErr *UpstreamError
		if ok := asUpstreamError(err, &upstreamErr); ok {
			writeAPIError(w, upstreamErr.StatusCode, upstreamErr.ErrorType, upstreamErr.Message)
			return
		}
		writeAPIError(w, http.StatusBadGateway, "api_error", "上游 API 调用失败: "+err.Error())
		return
	}
	defer resp.Body.Close()

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "当前响应不支持流式刷新")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	processor := newStreamProcessor(req.Model, inputTokens, conv.ToolNameMap, cacheCreation, cacheRead)
	writeSSEEvents(w, processor.initialEvents())
	flusher.Flush()

	decoder := NewEventStreamDecoder()
	buf := make([]byte, 32*1024)

	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			decoder.Feed(buf[:n])
			for {
				frame, ok, err := decoder.NextFrame()
				if err != nil {
					sendSSE(w, "error", map[string]any{
						"type":  "error",
						"error": map[string]any{"type": "api_error", "message": err.Error()},
					})
					writeSSEEvents(w, processor.finalEvents())
					flusher.Flush()
					return
				}
				if !ok {
					break
				}

				if frame.MessageType == "error" {
					logger.Warn("收到上游 error 帧，忽略并继续处理", "code", frame.ErrorCode, "payload", string(frame.Payload))
					continue
				}

				writeSSEEvents(w, processor.processFrame(*frame))
				flusher.Flush()
			}
		}

		if readErr != nil {
			if readErr != io.EOF {
				sendSSE(w, "error", map[string]any{
					"type":  "error",
					"error": map[string]any{"type": "api_error", "message": readErr.Error()},
				})
				writeSSEEvents(w, processor.finalEvents())
				flusher.Flush()
				return
			}
			break
		}
	}

	writeSSEEvents(w, processor.finalEvents())
	flusher.Flush()
}

// handleMessagesStreamBuffered 缓冲模式：等待上游流结束并从 contextUsageEvent 计算准确
// 的 input_tokens 后再一次性下发所有事件；期间每 25s 发送 ping 保活
func handleMessagesStreamBuffered(w http.ResponseWriter, r *http.Request, provider *Provider, req MessagesRequest, cacheCreation, cacheRead int) {
	conv, err := ConvertMessagesRequest(&req)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}

	inputTokens := CountAllTokens(req.Model, req.System, req.Messages, req.Tools)
	resp, err := provider.CallMessagesStream(r.Context(), conv.Request, conv.MappedModel)
	if err != nil {
		var upstreamErr *UpstreamError
		if ok := asUpstreamError(err, &upstreamErr); ok {
			writeAPIError(w, upstreamErr.StatusCode, upstreamErr.ErrorType, upstreamErr.Message)
			return
		}
		writeAPIError(w, http.StatusBadGateway, "api_error", "上游 API 调用失败: "+err.Error())
		return
	}
	defer resp.Body.Close()

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "当前响应不支持流式刷新")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	processor := newStreamProcessor(req.Model, inputTokens, conv.ToolNameMap, cacheCreation, cacheRead)
	buffered := processor.initialEvents()

	// 上游读取协程：把 body 拆分成 chunk 送到 channel
	type chunkMsg struct {
		data []byte
		err  error
	}
	chunks := make(chan chunkMsg, 4)
	go func() {
		defer close(chunks)
		buf := make([]byte, 32*1024)
		for {
			n, readErr := resp.Body.Read(buf)
			if n > 0 {
				payload := make([]byte, n)
				copy(payload, buf[:n])
				chunks <- chunkMsg{data: payload}
			}
			if readErr != nil {
				if readErr != io.EOF {
					chunks <- chunkMsg{err: readErr}
				}
				return
			}
		}
	}()

	decoder := NewEventStreamDecoder()
	pingTicker := time.NewTicker(25 * time.Second)
	defer pingTicker.Stop()

	emitError := func(msg string) {
		sendSSE(w, "error", map[string]any{
			"type": "error",
			"error": map[string]any{
				"type":    "api_error",
				"message": msg,
			},
		})
		buffered = append(buffered, processor.finalEvents()...)
		fixBufferedInputTokens(buffered, processor.actualInput)
		writeSSEEvents(w, buffered)
		flusher.Flush()
	}

loop:
	for {
		select {
		case <-r.Context().Done():
			return
		case <-pingTicker.C:
			_, _ = fmt.Fprint(w, "event: ping\ndata: {\"type\": \"ping\"}\n\n")
			flusher.Flush()
		case msg, ok := <-chunks:
			if !ok {
				break loop
			}
			if msg.err != nil {
				emitError(msg.err.Error())
				return
			}
			decoder.Feed(msg.data)
			for {
				frame, ok, err := decoder.NextFrame()
				if err != nil {
					emitError(err.Error())
					return
				}
				if !ok {
					break
				}
				if frame.MessageType == "error" {
					logger.Warn("收到上游 error 帧，忽略并继续处理", "code", frame.ErrorCode, "payload", string(frame.Payload))
					continue
				}
				buffered = append(buffered, processor.processFrame(*frame)...)
			}
		}
	}

	buffered = append(buffered, processor.finalEvents()...)
	fixBufferedInputTokens(buffered, processor.actualInput)
	writeSSEEvents(w, buffered)
	flusher.Flush()
}

// fixBufferedInputTokens 用从 contextUsageEvent 计算的准确值覆写 message_start 里的 input_tokens
func fixBufferedInputTokens(events []streamSSEEvent, actualInput int) {
	if actualInput <= 0 || len(events) == 0 {
		return
	}
	for i := range events {
		if events[i].Event != "message_start" {
			continue
		}
		data, ok := events[i].Data.(map[string]any)
		if !ok {
			return
		}
		msg, ok := data["message"].(map[string]any)
		if !ok {
			return
		}
		usage, ok := msg["usage"].(map[string]any)
		if !ok {
			return
		}
		usage["input_tokens"] = actualInput
		return
	}
}
