package respond

import (
	"encoding/json"
	"net/http"

	"github.com/anthropics/kiro-api-go/internal/model"
	"github.com/anthropics/kiro-api-go/internal/platform/logging"
)

func JSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		logging.Logger.Error("写出 JSON 响应失败", "err", err)
	}
}

func APIError(w http.ResponseWriter, status int, errorType, message string) {
	JSON(w, status, model.ErrorResponse{
		Error: model.ErrorDetail{
			Type:    errorType,
			Message: message,
		},
	})
}
