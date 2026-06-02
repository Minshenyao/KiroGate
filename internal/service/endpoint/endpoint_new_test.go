package endpoint

import (
	"strings"
	"testing"
)

// 编译期断言：两个端点都实现 KiroEndpoint
var (
	_ KiroEndpoint = (*IdeEndpoint)(nil)
	_ KiroEndpoint = (*CliEndpoint)(nil)
)

func TestCliEndpointBasics(t *testing.T) {
	e := NewCliEndpoint()
	if e.Name() != CLIEndpointName {
		t.Fatalf("Name=%q want %q", e.Name(), CLIEndpointName)
	}
	if e.ContentType() != "application/x-amz-json-1.0" {
		t.Fatalf("ContentType=%q", e.ContentType())
	}
}

func TestSetOriginKiroCLI(t *testing.T) {
	body := []byte(`{"conversationState":{"agentContinuationId":"abc","history":[{"userInputMessage":{"content":"hi","modelId":"m1","origin":"AI_EDITOR"}}],"currentMessage":{"userInputMessage":{"content":"now","origin":"AI_EDITOR"}}}}`)
	out := string(setOriginKiroCLI(body))

	if strings.Contains(out, "AI_EDITOR") {
		t.Fatal("origin 未被替换为 KIRO_CLI")
	}
	if !strings.Contains(out, "KIRO_CLI") {
		t.Fatal("缺少 KIRO_CLI origin")
	}
	if strings.Contains(out, "agentContinuationId") {
		t.Fatal("agentContinuationId 未被移除")
	}
	if strings.Contains(out, "modelId") {
		t.Fatal("历史消息 modelId 未被移除")
	}
}

func TestSetOriginKiroCLIInvalidJSON(t *testing.T) {
	body := []byte(`not-json "origin":"AI_EDITOR"`)
	out := string(setOriginKiroCLI(body))
	// 仍应完成字符串替换，即使无法解析 JSON
	if strings.Contains(out, "AI_EDITOR") {
		t.Fatal("非 JSON body 也应替换 origin 字符串")
	}
}

func TestDefaultIsAccountThrottled(t *testing.T) {
	throttled := []byte(`{"message":"Due to suspicious activity, we are imposing temporary limits on how frequently your account (d-xxx) can send a request to Kiro while we investigate."}`)
	if !defaultIsAccountThrottled(throttled) {
		t.Fatal("应识别为账号级风控")
	}
	if defaultIsAccountThrottled([]byte(`{"message":"Too many requests"}`)) {
		t.Fatal("普通 429 不应被识别为账号风控")
	}
	if defaultIsAccountThrottled([]byte(`suspicious activity detected`)) {
		t.Fatal("仅一半关键词不应命中")
	}
}

func TestDefaultIsMonthlyRequestLimit(t *testing.T) {
	cases := []struct {
		body string
		want bool
	}{
		{`{"reason":"MONTHLY_REQUEST_COUNT"}`, true},
		{`{"error":{"reason":"MONTHLY_REQUEST_COUNT"}}`, true},
		{`{"reason":"OVERAGE_REQUEST_LIMIT_EXCEEDED"}`, true},
		{`{"error":{"reason":"OVERAGE_REQUEST_LIMIT_EXCEEDED"}}`, true},
		{`{"reason":"DAILY_REQUEST_COUNT"}`, false},
		{`{"message":"some MONTHLY_REQUEST_COUNT-like phrase","reason":"OTHER"}`, false},
	}
	for _, c := range cases {
		if got := defaultIsMonthlyRequestLimit([]byte(c.body)); got != c.want {
			t.Fatalf("defaultIsMonthlyRequestLimit(%s)=%v want %v", c.body, got, c.want)
		}
	}
}
