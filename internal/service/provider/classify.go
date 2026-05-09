package provider

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
)

func classifyUpstreamResponse(status int, body []byte) upstreamClassification {
	class := upstreamClassification{}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err == nil {
		if reason, ok := payload["reason"].(string); ok {
			class.Reason = reason
		} else if errObj, ok := payload["error"].(map[string]any); ok {
			if reason, ok := errObj["reason"].(string); ok {
				class.Reason = reason
			}
		}
	}

	if class.Reason == "" {
		switch {
		case bytes.Contains(body, []byte("TEMPORARILY_SUSPENDED")):
			class.Reason = "TEMPORARILY_SUSPENDED"
		case bytes.Contains(body, []byte("MONTHLY_REQUEST_COUNT")):
			class.Reason = "MONTHLY_REQUEST_COUNT"
		case isTemporarySuspensionMessage(body):
			class.Reason = "TEMPORARILY_SUSPENDED"
		}
	}

	if status == http.StatusForbidden && class.Reason == "TEMPORARILY_SUSPENDED" {
		class.Suspended = true
	}
	if status == http.StatusTooManyRequests {
		class.RateLimited = true
	}
	if status == http.StatusPaymentRequired && class.Reason == "MONTHLY_REQUEST_COUNT" {
		class.QuotaExhausted = true
	}
	return class
}

func isTemporarySuspensionMessage(body []byte) bool {
	text := strings.ToLower(string(body))
	return strings.Contains(text, "temporarily is suspended") ||
		strings.Contains(text, "locked your account as a security precaution") ||
		strings.Contains(text, "contact our support team to verify your identity")
}
