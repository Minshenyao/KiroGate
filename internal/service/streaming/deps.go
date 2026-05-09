package streaming

import (
	"net/http"

	"github.com/anthropics/kiro-api-go/internal/model"
	"github.com/anthropics/kiro-api-go/internal/platform/identity"
	"github.com/anthropics/kiro-api-go/internal/platform/logging"
	"github.com/anthropics/kiro-api-go/internal/platform/respond"
	"github.com/anthropics/kiro-api-go/internal/service/provider"
	"github.com/anthropics/kiro-api-go/internal/service/tokens"
	"github.com/anthropics/kiro-api-go/internal/service/translator"
)

type Provider = provider.Provider
type UpstreamError = provider.UpstreamError
type MessagesRequest = model.MessagesRequest
type AnthropicResponse = model.AnthropicResponse
type ResponsePart = model.ResponsePart
type Usage = model.Usage
type ThinkingConfig = model.ThinkingConfig

var logger = logging.Logger

func ConvertMessagesRequest(req *MessagesRequest) (*translator.ConversionResult, error) {
	return translator.ConvertMessagesRequest(req)
}

func CountAllTokens(modelName string, system model.SystemMessages, messages []model.Message, tools []model.AnthropicTool) int {
	return tokens.CountAllTokens(modelName, system, messages, tools)
}

func CountTokensText(text string) int {
	return tokens.CountTokensText(text)
}

func ContextWindowSize(modelName string) int {
	return model.ContextWindowSize(modelName)
}

func writeAPIError(w http.ResponseWriter, status int, errorType, message string) {
	respond.APIError(w, status, errorType, message)
}

func newMessageID() string {
	return identity.NewMessageID()
}
