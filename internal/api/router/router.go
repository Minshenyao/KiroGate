package router

import (
	"net/http"
	"strings"

	"github.com/anthropics/kiro-api-go/internal/admin"
	"github.com/anthropics/kiro-api-go/internal/api/handler"
	"github.com/anthropics/kiro-api-go/internal/api/middleware"
	"github.com/anthropics/kiro-api-go/internal/config"
	"github.com/anthropics/kiro-api-go/internal/platform/logging"
	"github.com/anthropics/kiro-api-go/internal/service/credential"
	"github.com/anthropics/kiro-api-go/internal/service/promptcache"
	"github.com/anthropics/kiro-api-go/internal/service/provider"
)

var logger = logging.Logger

func Build(cfg config.Config, tm *credential.TokenManager, p *provider.Provider, cache *promptcache.Cache) *http.ServeMux {
	mux := http.NewServeMux()
	msgHandler := handler.NewMessageHandler(p, cache)

	mux.Handle("/healthz", http.HandlerFunc(handler.Health))
	mux.Handle("/v1/models", middleware.WithAPIKey(cfg.APIKey, http.HandlerFunc(handler.Models)))
	mux.Handle("/v1/messages", middleware.WithAPIKey(cfg.APIKey, http.HandlerFunc(msgHandler.Messages)))
	mux.Handle("/v1/messages/count_tokens", middleware.WithAPIKey(cfg.APIKey, http.HandlerFunc(handler.CountTokens)))
	mux.Handle("/cc/v1/messages", middleware.WithAPIKey(cfg.APIKey, http.HandlerFunc(msgHandler.MessagesCC)))
	mux.Handle("/cc/v1/messages/count_tokens", middleware.WithAPIKey(cfg.APIKey, http.HandlerFunc(handler.CountTokens)))

	adminKey := strings.TrimSpace(cfg.AdminAPIKey)
	if adminKey != "" {
		state := admin.NewState(adminKey, tm, p)
		admin.BuildRoutes(mux, state)
		admin.UIRoutes(mux)
		logger.Info("Admin API 已启用", "endpoints", "GET/POST /api/admin/credentials, etc.")
		logger.Info("Admin UI 已启用", "url", "GET /admin")
	} else {
		logger.Info("未设置 adminApiKey，Admin API 与 UI 未启用")
	}

	return mux
}
