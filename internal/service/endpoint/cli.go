package endpoint

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/anthropics/kiro-api-go/internal/platform/identity"
)

// ============================================================================
// CLI 端点（Amazon Q for CLI）
// ============================================================================
//
// 对应 Kiro CLI / Amazon Q for CLI 使用的 AWS JSON 协议端点：
//   - URL: https://q.{api_region}.amazonaws.com/（根路径 + x-amz-target 头）
//   - Content-Type: application/x-amz-json-1.0
//   - User-Agent: aws-sdk-rust 格式
//   - 请求体 origin: KIRO_CLI

const CLIEndpointName = "cli"

type CliEndpoint struct{}

func NewCliEndpoint() *CliEndpoint { return &CliEndpoint{} }

func (e *CliEndpoint) Name() string { return CLIEndpointName }

func (e *CliEndpoint) ContentType() string { return "application/x-amz-json-1.0" }

func (e *CliEndpoint) host(ctx *RequestContext) string {
	return fmt.Sprintf("q.%s.amazonaws.com", ctx.Credentials.EffectiveAPIRegion(*ctx.Config))
}

func (e *CliEndpoint) APIURL(ctx *RequestContext) string {
	return "https://" + e.host(ctx) + "/"
}

func (e *CliEndpoint) McpURL(ctx *RequestContext) string {
	return "https://" + e.host(ctx) + "/mcp"
}

func (e *CliEndpoint) UsageLimitsURL(ctx *RequestContext) string {
	return "https://" + e.host(ctx) + "/getUsageLimits?origin=AI_EDITOR&resourceType=AGENTIC_REQUEST"
}

func (e *CliEndpoint) userAgent(ctx *RequestContext) string {
	return fmt.Sprintf(
		"aws-sdk-rust/1.3.15 ua/2.1 api/codewhispererstreaming/0.1.14474 os/%s lang/rust/1.92.0 md/appVersion-%s app/AmazonQ-For-CLI",
		ctx.Config.SystemVersion, ctx.Config.KiroVersion)
}

func (e *CliEndpoint) xAmzUserAgent(ctx *RequestContext) string {
	return fmt.Sprintf(
		"aws-sdk-rust/1.3.15 ua/2.1 api/codewhispererstreaming/0.1.14474 os/%s lang/rust/1.92.0 m/F app/AmazonQ-For-CLI",
		ctx.Config.SystemVersion)
}

func (e *CliEndpoint) commonHeaders(req *http.Request, ctx *RequestContext) {
	req.Header.Set("x-amz-user-agent", e.xAmzUserAgent(ctx))
	req.Header.Set("user-agent", e.userAgent(ctx))
	req.Header.Set("host", e.host(ctx))
	req.Header.Set("amz-sdk-invocation-id", identity.NewUUID())
	req.Header.Set("amz-sdk-request", "attempt=1; max=3")
	req.Header.Set("Authorization", "Bearer "+ctx.Token)
}

func (e *CliEndpoint) DecorateAPI(req *http.Request, ctx *RequestContext) {
	req.Header.Set("x-amz-target", "AmazonCodeWhispererStreamingService.GenerateAssistantResponse")
	req.Header.Set("x-amzn-codewhisperer-optout", "false")
	e.commonHeaders(req, ctx)
	if ctx.Credentials.IsAPIKeyCredential() {
		req.Header.Set("tokentype", "API_KEY")
	}
}

func (e *CliEndpoint) DecorateMcp(req *http.Request, ctx *RequestContext) {
	e.commonHeaders(req, ctx)
	if strings.TrimSpace(ctx.Credentials.ProfileARN) != "" {
		req.Header.Set("x-amzn-kiro-profile-arn", ctx.Credentials.ProfileARN)
	}
	if ctx.Credentials.IsAPIKeyCredential() {
		req.Header.Set("tokentype", "API_KEY")
	}
}

// TransformAPIBody 将请求体转换为 KIRO_CLI 格式：
//  1. 所有 "AI_EDITOR" origin 替换为 "KIRO_CLI"
//  2. 移除 conversationState.agentContinuationId（Kiro CLI 不发送此字段）
//  3. 移除 history 中用户消息的 modelId（Kiro CLI 不在历史消息里发送此字段）
func (e *CliEndpoint) TransformAPIBody(body []byte, _ *RequestContext) []byte {
	return setOriginKiroCLI(body)
}

func (e *CliEndpoint) IsMonthlyRequestLimit(body []byte) bool {
	return defaultIsMonthlyRequestLimit(body)
}

func (e *CliEndpoint) IsBearerTokenInvalid(body []byte) bool {
	return defaultIsBearerTokenInvalid(body)
}

func (e *CliEndpoint) IsAccountThrottled(body []byte) bool {
	return defaultIsAccountThrottled(body)
}

func setOriginKiroCLI(body []byte) []byte {
	replaced := bytes.ReplaceAll(body, []byte(`"origin":"AI_EDITOR"`), []byte(`"origin":"KIRO_CLI"`))

	var root map[string]any
	if err := json.Unmarshal(replaced, &root); err != nil {
		return replaced
	}
	state, ok := root["conversationState"].(map[string]any)
	if !ok {
		return replaced
	}
	delete(state, "agentContinuationId")
	if history, ok := state["history"].([]any); ok {
		for _, item := range history {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if uim, ok := m["userInputMessage"].(map[string]any); ok {
				delete(uim, "modelId")
			}
		}
	}

	out, err := json.Marshal(root)
	if err != nil {
		return replaced
	}
	return out
}
