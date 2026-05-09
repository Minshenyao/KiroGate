package middleware

import (
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/anthropics/kiro-api-go/internal/platform/respond"
)

func WithAPIKey(apiKey string, next http.Handler) http.Handler {
	expected := []byte(apiKey)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimSpace(r.Header.Get("x-api-key"))
		if key == "" {
			authz := strings.TrimSpace(r.Header.Get("Authorization"))
			if strings.HasPrefix(strings.ToLower(authz), "bearer ") {
				key = strings.TrimSpace(authz[7:])
			}
		}

		if key == "" || subtle.ConstantTimeCompare([]byte(key), expected) != 1 {
			respond.APIError(w, http.StatusUnauthorized, "authentication_error", "Invalid API key")
			return
		}
		next.ServeHTTP(w, r)
	})
}
