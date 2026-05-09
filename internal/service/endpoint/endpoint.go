package endpoint

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/anthropics/kiro-api-go/internal/config"
	"github.com/anthropics/kiro-api-go/internal/platform/identity"
	"github.com/anthropics/kiro-api-go/internal/service/credential"
)

type Config = config.Config
type Credential = credential.Credential

// RequestContext 打包单次调用已确定的信息，供 endpoint 实现读取
type RequestContext struct {
	Credentials *Credential
	Token       string
	MachineID   string
	Config      *Config
}

// KiroEndpoint 抽象不同 Kiro 端点（ide / cli / ...）的请求差异
// Provider 按凭据 endpoint 字段（或 config.DefaultEndpoint）选择实现
type KiroEndpoint interface {
	Name() string
	APIURL(ctx *RequestContext) string
	McpURL(ctx *RequestContext) string
	UsageLimitsURL(ctx *RequestContext) string

	// DecorateAPI / DecorateMcp 追加端点特有请求头
	// Provider 已负责设置 Content-Type、Connection 和 body
	DecorateAPI(req *http.Request, ctx *RequestContext)
	DecorateMcp(req *http.Request, ctx *RequestContext)

	// TransformAPIBody 允许端点对请求体做加工（如注入 profileArn）
	TransformAPIBody(body []byte, ctx *RequestContext) []byte

	// 错误识别
	IsMonthlyRequestLimit(body []byte) bool
	IsBearerTokenInvalid(body []byte) bool
}

// defaultIsMonthlyRequestLimit 匹配顶层 reason 和嵌套 error.reason
func defaultIsMonthlyRequestLimit(body []byte) bool {
	if bytes.Contains(body, []byte("MONTHLY_REQUEST_COUNT")) {
		return true
	}
	var obj map[string]any
	if err := json.Unmarshal(body, &obj); err != nil {
		return false
	}
	if s, ok := obj["reason"].(string); ok && s == "MONTHLY_REQUEST_COUNT" {
		return true
	}
	if errObj, ok := obj["error"].(map[string]any); ok {
		if s, ok := errObj["reason"].(string); ok && s == "MONTHLY_REQUEST_COUNT" {
			return true
		}
	}
	return false
}

func defaultIsBearerTokenInvalid(body []byte) bool {
	return bytes.Contains(body, []byte("The bearer token included in the request is invalid"))
}

// ============================================================================
// IdE 端点
// ============================================================================

const IDEEndpointName = "ide"

type IdeEndpoint struct{}

func NewIdeEndpoint() *IdeEndpoint { return &IdeEndpoint{} }

func (e *IdeEndpoint) Name() string { return IDEEndpointName }

func (e *IdeEndpoint) host(ctx *RequestContext) string {
	return fmt.Sprintf("q.%s.amazonaws.com", ctx.Credentials.EffectiveAPIRegion(*ctx.Config))
}

func (e *IdeEndpoint) APIURL(ctx *RequestContext) string {
	return "https://" + e.host(ctx) + "/generateAssistantResponse"
}

func (e *IdeEndpoint) McpURL(ctx *RequestContext) string {
	return "https://" + e.host(ctx) + "/mcp"
}

func (e *IdeEndpoint) UsageLimitsURL(ctx *RequestContext) string {
	return "https://" + e.host(ctx) + "/getUsageLimits?origin=AI_EDITOR&resourceType=AGENTIC_REQUEST"
}

func (e *IdeEndpoint) xAmzUserAgent(ctx *RequestContext) string {
	return fmt.Sprintf("aws-sdk-js/1.0.34 KiroIDE-%s-%s", ctx.Config.KiroVersion, ctx.MachineID)
}

func (e *IdeEndpoint) userAgent(ctx *RequestContext) string {
	return fmt.Sprintf("aws-sdk-js/1.0.34 ua/2.1 os/%s lang/js md/nodejs#%s api/codewhispererstreaming#1.0.34 m/E KiroIDE-%s-%s",
		ctx.Config.SystemVersion, ctx.Config.NodeVersion, ctx.Config.KiroVersion, ctx.MachineID)
}

func (e *IdeEndpoint) commonHeaders(req *http.Request, ctx *RequestContext) {
	host := e.host(ctx)
	req.Header.Set("x-amz-user-agent", e.xAmzUserAgent(ctx))
	req.Header.Set("user-agent", e.userAgent(ctx))
	req.Header.Set("host", host)
	req.Header.Set("amz-sdk-invocation-id", identity.NewUUID())
	req.Header.Set("amz-sdk-request", "attempt=1; max=3")
	req.Header.Set("Authorization", "Bearer "+ctx.Token)
	if ctx.Credentials.IsAPIKeyCredential() {
		req.Header.Set("tokentype", "API_KEY")
	}
}

func (e *IdeEndpoint) DecorateAPI(req *http.Request, ctx *RequestContext) {
	req.Header.Set("x-amzn-codewhisperer-optout", "true")
	req.Header.Set("x-amzn-kiro-agent-mode", "vibe")
	e.commonHeaders(req, ctx)
}

func (e *IdeEndpoint) DecorateMcp(req *http.Request, ctx *RequestContext) {
	e.commonHeaders(req, ctx)
	if strings.TrimSpace(ctx.Credentials.ProfileARN) != "" {
		req.Header.Set("x-amzn-kiro-profile-arn", ctx.Credentials.ProfileARN)
	}
}

// TransformAPIBody 将 profileArn 注入请求体 JSON 根对象
func (e *IdeEndpoint) TransformAPIBody(body []byte, ctx *RequestContext) []byte {
	if strings.TrimSpace(ctx.Credentials.ProfileARN) == "" {
		return body
	}
	var obj map[string]any
	if err := json.Unmarshal(body, &obj); err != nil {
		return body
	}
	obj["profileArn"] = ctx.Credentials.ProfileARN
	out, err := json.Marshal(obj)
	if err != nil {
		return body
	}
	return out
}

func (e *IdeEndpoint) IsMonthlyRequestLimit(body []byte) bool {
	return defaultIsMonthlyRequestLimit(body)
}

func (e *IdeEndpoint) IsBearerTokenInvalid(body []byte) bool {
	return defaultIsBearerTokenInvalid(body)
}
