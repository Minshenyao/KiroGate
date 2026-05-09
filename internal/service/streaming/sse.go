package streaming

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

func writeSSEEvents(w http.ResponseWriter, events []streamSSEEvent) {
	for _, event := range events {
		sendSSE(w, event.Event, event.Data)
	}
}

func sendSSE(w http.ResponseWriter, event string, data any) {
	body, err := json.Marshal(data)
	if err != nil {
		logger.Error("SSE 序列化失败", "event", event, "err", err)
		return
	}
	_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, body)
}

func safeFlushPrefix(buffer, tag string) (string, string) {
	if buffer == "" {
		return "", ""
	}
	keep := longestSuffixPrefixOverlap(buffer, tag)
	if keep >= len(buffer) {
		return "", buffer
	}
	return buffer[:len(buffer)-keep], buffer[len(buffer)-keep:]
}

func longestSuffixPrefixOverlap(buffer, tag string) int {
	maxCheck := len(tag) - 1
	if len(buffer) < maxCheck {
		maxCheck = len(buffer)
	}
	for size := maxCheck; size > 0; size-- {
		if strings.HasSuffix(buffer, tag[:size]) {
			return size
		}
	}
	return 0
}

func estimateTokens(text string) int {
	return CountTokensText(text)
}

func asUpstreamError(err error, target **UpstreamError) bool {
	if err == nil {
		return false
	}
	if ue, ok := err.(*UpstreamError); ok {
		*target = ue
		return true
	}
	return false
}
