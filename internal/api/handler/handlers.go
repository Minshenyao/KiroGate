package handler

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/anthropics/kiro-api-go/internal/model"
	"github.com/anthropics/kiro-api-go/internal/platform/logging"
	"github.com/anthropics/kiro-api-go/internal/platform/respond"
	"github.com/anthropics/kiro-api-go/internal/service/promptcache"
	"github.com/anthropics/kiro-api-go/internal/service/provider"
	"github.com/anthropics/kiro-api-go/internal/service/streaming"
	"github.com/anthropics/kiro-api-go/internal/service/tokens"
	"github.com/anthropics/kiro-api-go/internal/service/translator"
	"github.com/anthropics/kiro-api-go/internal/service/websearch"
)

var logger = logging.Logger

type MessageHandler struct {
	provider *provider.Provider
	cache    *promptcache.Cache
}

func NewMessageHandler(p *provider.Provider, cache *promptcache.Cache) *MessageHandler {
	return &MessageHandler{provider: p, cache: cache}
}

func Health(w http.ResponseWriter, _ *http.Request) {
	respond.JSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func Models(w http.ResponseWriter, _ *http.Request) {
	entries := model.SupportedModels()
	data := make([]map[string]any, 0, len(entries))
	for _, m := range entries {
		data = append(data, map[string]any{
			"id":           m.ID,
			"object":       "model",
			"created":      m.Created,
			"owned_by":     "anthropic",
			"display_name": m.DisplayName,
			"type":         "chat",
			"max_tokens":   m.MaxTokens,
		})
	}
	respond.JSON(w, http.StatusOK, map[string]any{
		"object": "list",
		"data":   data,
	})
}

func CountTokens(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()

	var req model.CountTokensRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respond.APIError(w, http.StatusBadRequest, "invalid_request_error", "请求体不是合法 JSON")
		return
	}

	total := tokens.CountAllTokens(req.Model, req.System, req.Messages, req.Tools)
	respond.JSON(w, http.StatusOK, model.CountTokensResponse{InputTokens: total})
}

func (h *MessageHandler) Messages(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		respond.APIError(w, http.StatusMethodNotAllowed, "invalid_request_error", "只支持 POST 方法")
		return
	}
	defer r.Body.Close()

	var req model.MessagesRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respond.APIError(w, http.StatusBadRequest, "invalid_request_error", "请求体不是合法 JSON")
		return
	}
	translator.ApplyThinkingOverride(&req)

	if websearch.HasWebSearchTool(&req) {
		logger.Info("检测到 WebSearch 工具，路由到 WebSearch 处理")
		websearch.HandleWebSearchRequest(w, r, h.provider, req)
		return
	}

	cacheCreation, cacheRead := h.cache.ComputeCacheUsage(&req)

	if req.Stream {
		streaming.HandleMessagesStream(w, r, h.provider, req, cacheCreation, cacheRead)
		return
	}

	conv, err := translator.ConvertMessagesRequest(&req)
	if err != nil {
		respond.APIError(w, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}

	inputTokens := tokens.CountAllTokens(req.Model, req.System, req.Messages, req.Tools)
	result, err := h.provider.CallMessages(r.Context(), conv.Request, conv.MappedModel)
	if err != nil {
		var upstreamErr *provider.UpstreamError
		if errors.As(err, &upstreamErr) {
			respond.APIError(w, upstreamErr.StatusCode, upstreamErr.ErrorType, upstreamErr.Message)
			return
		}
		respond.APIError(w, http.StatusBadGateway, "api_error", "上游 API 调用失败: "+err.Error())
		return
	}

	resp, err := streaming.BuildAnthropicResponse(result.Body, &req, inputTokens, conv.ToolNameMap, cacheCreation, cacheRead)
	if err != nil {
		respond.APIError(w, http.StatusBadGateway, "api_error", "上游响应解析失败: "+err.Error())
		return
	}

	respond.JSON(w, http.StatusOK, resp)
}

func (h *MessageHandler) MessagesCC(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		respond.APIError(w, http.StatusMethodNotAllowed, "invalid_request_error", "只支持 POST 方法")
		return
	}
	defer r.Body.Close()

	var req model.MessagesRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respond.APIError(w, http.StatusBadRequest, "invalid_request_error", "请求体不是合法 JSON")
		return
	}
	translator.ApplyThinkingOverride(&req)

	if websearch.HasWebSearchTool(&req) {
		logger.Info("检测到 WebSearch 工具，路由到 WebSearch 处理")
		websearch.HandleWebSearchRequest(w, r, h.provider, req)
		return
	}

	if req.Stream {
		cacheCreation, cacheRead := h.cache.ComputeCacheUsage(&req)
		streaming.HandleMessagesStreamBuffered(w, r, h.provider, req, cacheCreation, cacheRead)
		return
	}

	h.Messages(w, r)
}
