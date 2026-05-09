package websearch

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"strings"
	"time"

	"github.com/anthropics/kiro-api-go/internal/model"
	"github.com/anthropics/kiro-api-go/internal/platform/identity"
	"github.com/anthropics/kiro-api-go/internal/platform/logging"
	"github.com/anthropics/kiro-api-go/internal/platform/respond"
	"github.com/anthropics/kiro-api-go/internal/service/provider"
	"github.com/anthropics/kiro-api-go/internal/service/streaming"
	"github.com/anthropics/kiro-api-go/internal/service/tokens"
)

const webSearchPrefix = "Perform a web search for the query: "

type WebSearchResults struct {
	Results      []WebSearchResult `json:"results"`
	TotalResults *int              `json:"totalResults,omitempty"`
	Query        *string           `json:"query,omitempty"`
	Error        *string           `json:"error,omitempty"`
}

type WebSearchResult struct {
	Title                string  `json:"title"`
	URL                  string  `json:"url"`
	Snippet              *string `json:"snippet,omitempty"`
	PublishedDate        *int64  `json:"publishedDate,omitempty"`
	ID                   *string `json:"id,omitempty"`
	Domain               *string `json:"domain,omitempty"`
	MaxVerbatimWordLimit *int    `json:"maxVerbatimWordLimit,omitempty"`
	PublicDomain         *bool   `json:"publicDomain,omitempty"`
}

func HasWebSearchTool(req *model.MessagesRequest) bool {
	return len(req.Tools) == 1 && req.Tools[0].Name == "web_search"
}

func extractSearchQuery(req *model.MessagesRequest) string {
	if len(req.Messages) == 0 {
		return ""
	}
	raw := req.Messages[0].Content

	var asString string
	if json.Unmarshal(raw, &asString) == nil {
		return strings.TrimPrefix(asString, webSearchPrefix)
	}

	var blocks []model.ContentBlock
	if err := json.Unmarshal(raw, &blocks); err != nil || len(blocks) == 0 {
		return ""
	}
	if blocks[0].Type != "text" {
		return ""
	}
	return strings.TrimPrefix(blocks[0].Text, webSearchPrefix)
}

func generateRandomAlnum(length int, charset string) string {
	b := make([]byte, length)
	for i := range b {
		b[i] = charset[rand.Intn(len(charset))]
	}
	return string(b)
}

func createMcpRequest(query string) (string, *provider.McpRequest) {
	const mixed = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	const lower = "abcdefghijklmnopqrstuvwxyz0123456789"

	random22 := generateRandomAlnum(22, mixed)
	random8 := generateRandomAlnum(8, lower)
	timestamp := time.Now().UnixMilli()

	requestID := fmt.Sprintf("web_search_tooluse_%s_%d_%s", random22, timestamp, random8)
	toolUseID := "srvtoolu_" + strings.ReplaceAll(identity.NewUUID(), "-", "")

	return toolUseID, &provider.McpRequest{
		ID:      requestID,
		JsonRPC: "2.0",
		Method:  "tools/call",
		Params: provider.McpParams{
			Name: "web_search",
			Arguments: provider.McpArguments{
				Query: query,
			},
		},
	}
}

func parseSearchResults(resp *provider.McpResponse) *WebSearchResults {
	if resp == nil || resp.Result == nil || len(resp.Result.Content) == 0 {
		return nil
	}
	content := resp.Result.Content[0]
	if content.Type != "text" {
		return nil
	}
	var results WebSearchResults
	if err := json.Unmarshal([]byte(content.Text), &results); err != nil {
		return nil
	}
	return &results
}

func HandleWebSearchRequest(w http.ResponseWriter, r *http.Request, p *provider.Provider, req model.MessagesRequest) {
	query := extractSearchQuery(&req)
	if query == "" {
		respond.APIError(w, http.StatusBadRequest, "invalid_request_error", "无法从消息中提取搜索查询")
		return
	}

	logging.Logger.Info("处理 WebSearch 请求", "query", query)

	toolUseID, mcpReq := createMcpRequest(query)

	var searchResults *WebSearchResults
	mcpResp, err := p.CallMcp(r.Context(), mcpReq)
	if err != nil {
		logging.Logger.Warn("MCP API 调用失败", "err", err)
	} else {
		searchResults = parseSearchResults(mcpResp)
	}

	inputTokens := tokens.CountAllTokens(req.Model, req.System, req.Messages, req.Tools)
	events := generateWebSearchEvents(req.Model, query, toolUseID, searchResults, inputTokens)

	flusher, ok := w.(http.Flusher)
	if !ok {
		respond.APIError(w, http.StatusInternalServerError, "internal_error", "当前响应不支持流式刷新")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	streaming.WriteSSEEvents(w, events)
	flusher.Flush()
}

func generateWebSearchEvents(modelName, query, toolUseID string, results *WebSearchResults, inputTokens int) []streaming.SSEEvent {
	events := make([]streaming.SSEEvent, 0, 16)
	messageID := "msg_" + strings.ReplaceAll(identity.NewUUID(), "-", "")[:24]

	events = append(events, streaming.SSEEvent{
		Event: "message_start",
		Data: map[string]any{
			"type": "message_start",
			"message": map[string]any{
				"id":          messageID,
				"type":        "message",
				"role":        "assistant",
				"model":       modelName,
				"content":     []any{},
				"stop_reason": nil,
				"usage": map[string]any{
					"input_tokens":                inputTokens,
					"output_tokens":               0,
					"cache_creation_input_tokens": 0,
					"cache_read_input_tokens":     0,
				},
			},
		},
	})

	decisionText := fmt.Sprintf("I'll search for %q.", query)
	events = append(events,
		streaming.SSEEvent{
			Event: "content_block_start",
			Data: map[string]any{
				"type":  "content_block_start",
				"index": 0,
				"content_block": map[string]any{
					"type": "text",
					"text": "",
				},
			},
		},
		streaming.SSEEvent{
			Event: "content_block_delta",
			Data: map[string]any{
				"type":  "content_block_delta",
				"index": 0,
				"delta": map[string]any{
					"type": "text_delta",
					"text": decisionText,
				},
			},
		},
		streaming.SSEEvent{
			Event: "content_block_stop",
			Data: map[string]any{
				"type":  "content_block_stop",
				"index": 0,
			},
		},
	)

	events = append(events,
		streaming.SSEEvent{
			Event: "content_block_start",
			Data: map[string]any{
				"type":  "content_block_start",
				"index": 1,
				"content_block": map[string]any{
					"id":    toolUseID,
					"type":  "server_tool_use",
					"name":  "web_search",
					"input": map[string]any{"query": query},
				},
			},
		},
		streaming.SSEEvent{
			Event: "content_block_stop",
			Data: map[string]any{
				"type":  "content_block_stop",
				"index": 1,
			},
		},
	)

	var searchContent []map[string]any
	if results != nil {
		searchContent = make([]map[string]any, 0, len(results.Results))
		for _, result := range results.Results {
			var pageAge any
			if result.PublishedDate != nil {
				t := time.UnixMilli(*result.PublishedDate).UTC()
				pageAge = t.Format("January 2, 2006")
			}
			snippet := ""
			if result.Snippet != nil {
				snippet = *result.Snippet
			}
			searchContent = append(searchContent, map[string]any{
				"type":              "web_search_result",
				"title":             result.Title,
				"url":               result.URL,
				"encrypted_content": snippet,
				"page_age":          pageAge,
			})
		}
	} else {
		searchContent = []map[string]any{}
	}

	events = append(events,
		streaming.SSEEvent{
			Event: "content_block_start",
			Data: map[string]any{
				"type":  "content_block_start",
				"index": 2,
				"content_block": map[string]any{
					"type":    "web_search_tool_result",
					"content": searchContent,
				},
			},
		},
		streaming.SSEEvent{
			Event: "content_block_stop",
			Data: map[string]any{
				"type":  "content_block_stop",
				"index": 2,
			},
		},
	)

	summary := generateSearchSummary(query, results)
	events = append(events, streaming.SSEEvent{
		Event: "content_block_start",
		Data: map[string]any{
			"type":  "content_block_start",
			"index": 3,
			"content_block": map[string]any{
				"type": "text",
				"text": "",
			},
		},
	})

	runes := []rune(summary)
	chunkSize := 100
	for i := 0; i < len(runes); i += chunkSize {
		end := i + chunkSize
		if end > len(runes) {
			end = len(runes)
		}
		events = append(events, streaming.SSEEvent{
			Event: "content_block_delta",
			Data: map[string]any{
				"type":  "content_block_delta",
				"index": 3,
				"delta": map[string]any{
					"type": "text_delta",
					"text": string(runes[i:end]),
				},
			},
		})
	}

	events = append(events,
		streaming.SSEEvent{
			Event: "content_block_stop",
			Data: map[string]any{
				"type":  "content_block_stop",
				"index": 3,
			},
		},
		streaming.SSEEvent{
			Event: "message_delta",
			Data: map[string]any{
				"type": "message_delta",
				"delta": map[string]any{
					"stop_reason": "end_turn",
				},
				"usage": map[string]any{
					"output_tokens": (len(summary) + 3) / 4,
					"server_tool_use": map[string]any{
						"web_search_requests": 1,
					},
				},
			},
		},
		streaming.SSEEvent{
			Event: "message_stop",
			Data: map[string]any{
				"type": "message_stop",
			},
		},
	)

	return events
}

func generateSearchSummary(query string, results *WebSearchResults) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Here are the search results for %q:\n\n", query)

	if results != nil {
		for i, result := range results.Results {
			fmt.Fprintf(&b, "%d. **%s**\n", i+1, result.Title)
			if result.Snippet != nil {
				snippet := *result.Snippet
				runes := []rune(snippet)
				if len(runes) > 200 {
					snippet = string(runes[:200]) + "..."
				}
				fmt.Fprintf(&b, "   %s\n", snippet)
			}
			fmt.Fprintf(&b, "   Source: %s\n\n", result.URL)
		}
	} else {
		b.WriteString("No results found.\n")
	}

	b.WriteString("\nPlease note that these are web search results and may not be fully accurate or up-to-date.")
	return b.String()
}
