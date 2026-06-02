package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math/rand"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/anthropics/kiro-api-go/internal/config"
	"github.com/anthropics/kiro-api-go/internal/platform/httpclient"
	"github.com/anthropics/kiro-api-go/internal/service/credential"
)

type testEndpoint struct{}

func (e testEndpoint) Name() string { return "test" }

func (e testEndpoint) ContentType() string { return "application/json" }

func (e testEndpoint) APIURL(_ *RequestContext) string { return "http://127.0.0.1" }

func (e testEndpoint) McpURL(_ *RequestContext) string { return "http://127.0.0.1" }

func (e testEndpoint) UsageLimitsURL(_ *RequestContext) string { return "http://127.0.0.1" }

func (e testEndpoint) DecorateAPI(_ *http.Request, _ *RequestContext) {}

func (e testEndpoint) DecorateMcp(_ *http.Request, _ *RequestContext) {}

func (e testEndpoint) TransformAPIBody(body []byte, _ *RequestContext) []byte { return body }

func (e testEndpoint) IsMonthlyRequestLimit(body []byte) bool {
	return strings.Contains(string(body), "MONTHLY_REQUEST_COUNT")
}

func (e testEndpoint) IsBearerTokenInvalid(body []byte) bool {
	return strings.Contains(string(body), "The bearer token included in the request is invalid")
}

func (e testEndpoint) IsAccountThrottled(body []byte) bool {
	return strings.Contains(string(body), "suspicious activity") &&
		strings.Contains(string(body), "temporary limits")
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func TestRetryDelayExponential(t *testing.T) {
	rand.Seed(1)
	prev := time.Duration(0)
	for i := 0; i < 4; i++ {
		d := retryDelay(i)
		if d <= 0 {
			t.Fatalf("attempt %d: delay 非正数: %v", i, d)
		}
		if d > 2500*time.Millisecond {
			t.Errorf("attempt %d: delay 超出上限: %v", i, d)
		}
		if i > 0 && d < prev/2 {
			t.Errorf("attempt %d: delay 明显低于上轮 %v，可能未退避", i, prev)
		}
		prev = d
	}
	for i := 0; i < 20; i++ {
		d := retryDelay(10)
		if d > 2500*time.Millisecond {
			t.Errorf("大 attempt delay 超上限: %v", d)
		}
	}
}

func TestPickNextCandidate(t *testing.T) {
	initial := []int{3, 1, 4, 1, 5}
	tried := map[int]struct{}{}
	if got := pickNextCandidate(initial, tried); got != 3 {
		t.Errorf("第一次取应为 3，got %d", got)
	}
	tried[3] = struct{}{}
	if got := pickNextCandidate(initial, tried); got != 1 {
		t.Errorf("去掉 3 后取 1，got %d", got)
	}
	tried[1] = struct{}{}
	if got := pickNextCandidate(initial, tried); got != 4 {
		t.Errorf("去掉 1 后取 4，got %d", got)
	}
	tried[4] = struct{}{}
	tried[5] = struct{}{}
	if got := pickNextCandidate(initial, tried); got != -1 {
		t.Errorf("全部 tried 后应返回 -1，got %d", got)
	}
}

func TestClassifyUpstreamResponse(t *testing.T) {
	cases := []struct {
		name          string
		status        int
		body          string
		wantSuspended bool
		wantRateLimit bool
		wantQuota     bool
		wantReason    string
	}{
		{"suspended 403", 403, `{"reason":"TEMPORARILY_SUSPENDED"}`, true, false, false, "TEMPORARILY_SUSPENDED"},
		{"suspended nested", 403, `{"error":{"reason":"TEMPORARILY_SUSPENDED"}}`, true, false, false, "TEMPORARILY_SUSPENDED"},
		{"quota 402", 402, `{"reason":"MONTHLY_REQUEST_COUNT"}`, false, false, true, "MONTHLY_REQUEST_COUNT"},
		{"rate limit 429", 429, `{}`, false, true, false, ""},
		{"suspended text fallback", 403, `plain body TEMPORARILY_SUSPENDED foo`, true, false, false, "TEMPORARILY_SUSPENDED"},
		{"suspended support message fallback", 403, `{"message":"Your User ID temporarily is suspended. We've locked your account as a security precaution. To restore access, please contact our support team to verify your identity.","reason":null}`, true, false, false, "TEMPORARILY_SUSPENDED"},
	}
	for _, tc := range cases {
		c := classifyUpstreamResponse(tc.status, []byte(tc.body))
		if c.Suspended != tc.wantSuspended || c.RateLimited != tc.wantRateLimit || c.QuotaExhausted != tc.wantQuota {
			t.Errorf("%s: got %+v", tc.name, c)
		}
		if tc.wantReason != "" && c.Reason != tc.wantReason {
			t.Errorf("%s: reason got %q want %q", tc.name, c.Reason, tc.wantReason)
		}
	}
}

func TestShouldStopAllOnForbidden(t *testing.T) {
	if !shouldStopAllOnForbidden(http.StatusForbidden, upstreamClassification{Suspended: true}) {
		t.Fatalf("suspended 403 应触发 stopAll")
	}
	if shouldStopAllOnForbidden(http.StatusForbidden, upstreamClassification{}) {
		t.Fatalf("普通 403 不应触发 stopAll")
	}
	if shouldStopAllOnForbidden(http.StatusUnauthorized, upstreamClassification{Suspended: true}) {
		t.Fatalf("401 不应触发 stopAll")
	}
}

func TestRecoverSuspendedCredentialRestoresOnUsageSuccess(t *testing.T) {
	tm := credential.NewTokenManager(config.DefaultConfig(), []credential.Credential{
		{ID: 1, AuthMethod: "api_key", KiroAPIKey: "ksk_test"},
	}, "", true)
	tm.MarkSuspended(0, "TEMPORARILY_SUSPENDED")

	p := newTestProvider(tm)

	status, err := p.handleSuspendedProbeResult(1, credential.Credential{ID: 1}, []byte(`{
		"subscriptionInfo":{"subscriptionTitle":"Pro"},
		"usageBreakdownList":[{"currentUsageWithPrecision":1,"usageLimitWithPrecision":10}]
	}`), http.StatusOK)
	if err != nil {
		t.Fatalf("handleSuspendedProbeResult() err = %v", err)
	}
	if status != suspendedRecoveryRecovered {
		t.Fatalf("handleSuspendedProbeResult() status = %q, want %q", status, suspendedRecoveryRecovered)
	}
	if ids := tm.SuspendedCredentialIDs(); len(ids) != 0 {
		t.Fatalf("恢复后仍存在挂起凭据: %v", ids)
	}
	st := tm.RuntimeState(0)
	if st.Suspended || st.QuotaExhausted {
		t.Fatalf("恢复后状态异常: %+v", st)
	}
}

func TestRecoverSuspendedCredentialKeepsSuspended(t *testing.T) {
	tm := credential.NewTokenManager(config.DefaultConfig(), []credential.Credential{
		{ID: 1, AuthMethod: "api_key", KiroAPIKey: "ksk_test"},
	}, "", true)
	tm.MarkSuspended(0, "TEMPORARILY_SUSPENDED")

	p := newTestProvider(tm)

	status, err := p.handleSuspendedProbeResult(1, credential.Credential{ID: 1}, []byte(`{"reason":"TEMPORARILY_SUSPENDED"}`), http.StatusForbidden)
	if err != nil {
		t.Fatalf("handleSuspendedProbeResult() err = %v", err)
	}
	if status != suspendedRecoveryStillSuspended {
		t.Fatalf("handleSuspendedProbeResult() status = %q, want %q", status, suspendedRecoveryStillSuspended)
	}
	if ids := tm.SuspendedCredentialIDs(); len(ids) != 1 || ids[0] != 1 {
		t.Fatalf("应保持挂起状态，实际 ids=%v", ids)
	}
}

func TestRecoverSuspendedCredentialMarksQuotaExhausted(t *testing.T) {
	tm := credential.NewTokenManager(config.DefaultConfig(), []credential.Credential{
		{ID: 1, AuthMethod: "api_key", KiroAPIKey: "ksk_test"},
	}, "", true)
	tm.MarkSuspended(0, "TEMPORARILY_SUSPENDED")

	p := newTestProvider(tm)

	status, err := p.handleSuspendedProbeResult(1, credential.Credential{ID: 1}, []byte(`{"reason":"MONTHLY_REQUEST_COUNT"}`), http.StatusPaymentRequired)
	if err != nil {
		t.Fatalf("handleSuspendedProbeResult() err = %v", err)
	}
	if status != suspendedRecoveryQuotaExhausted {
		t.Fatalf("handleSuspendedProbeResult() status = %q, want %q", status, suspendedRecoveryQuotaExhausted)
	}
	st := tm.RuntimeState(0)
	if st.Suspended || !st.QuotaExhausted {
		t.Fatalf("应解除挂起并标记配额耗尽，实际状态: %+v", st)
	}
}

func TestRecoverSuspendedCredentialsSkipsWhenAlreadyRunning(t *testing.T) {
	tm := credential.NewTokenManager(config.DefaultConfig(), []credential.Credential{
		{ID: 1, AuthMethod: "api_key", KiroAPIKey: "ksk_test"},
	}, "", true)
	tm.MarkSuspended(0, "TEMPORARILY_SUSPENDED")
	p := newTestProvider(tm)

	if !p.beginSuspendedRecovery() {
		t.Fatalf("beginSuspendedRecovery() = false, want true")
	}
	defer p.endSuspendedRecovery(SuspendedRecoveryResult{})

	result := p.RecoverSuspendedCredentials(context.Background())
	if !result.Running {
		t.Fatalf("RecoverSuspendedCredentials().Running = false, want true: %+v", result)
	}
	if result.Checked != 0 {
		t.Fatalf("running result should not scan credentials: %+v", result)
	}
}

func newTestProvider(tm *credential.TokenManager) *Provider {
	return &Provider{
		config:          config.DefaultConfig(),
		tokenManager:    tm,
		endpoints:       map[string]KiroEndpoint{IDEEndpointName: testEndpoint{}},
		defaultEndpoint: IDEEndpointName,
	}
}

func TestProbeCredentialsMarksAvailable(t *testing.T) {
	oldBuildHTTPClient := buildHTTPClient
	buildHTTPClient = func(_ *httpclient.ProxySettings, _ time.Duration) *http.Client {
		return &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			body, _ := json.Marshal(map[string]any{
				"subscriptionInfo": map[string]any{"subscriptionTitle": "Pro"},
				"usageBreakdownList": []map[string]any{
					{
						"currentUsageWithPrecision": 1,
						"usageLimitWithPrecision":   10,
					},
				},
			})
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(bytes.NewReader(body)),
			}, nil
		})}
	}
	defer func() { buildHTTPClient = oldBuildHTTPClient }()

	tm := credential.NewTokenManager(config.DefaultConfig(), []credential.Credential{
		{ID: 1, AuthMethod: "api_key", KiroAPIKey: "ksk_test", Disabled: true, DisabledReason: "too_many_failures"},
	}, "", true)
	tm.MarkSuspended(0, "TEMPORARILY_SUSPENDED")

	p := &Provider{
		config:       config.DefaultConfig(),
		tokenManager: tm,
		endpoints: map[string]KiroEndpoint{
			IDEEndpointName: usageURLTestEndpoint{url: "http://probe.test/usage"},
		},
		defaultEndpoint: IDEEndpointName,
	}

	result := p.ProbeCredentials(context.Background(), CredentialProbeOptions{
		IDs:         []int64{1},
		Concurrency: 2,
		Timeout:     5 * time.Second,
	})
	if result.Checked != 1 || result.Available != 1 || result.Failed != 0 {
		t.Fatalf("unexpected result: %+v", result)
	}
	cred, ok := tm.GetCredentialByID(1)
	if !ok {
		t.Fatalf("credential #1 不存在")
	}
	if cred.Disabled {
		t.Fatalf("探测成功后应恢复 disabled=false: %+v", cred)
	}
	st := tm.RuntimeState(0)
	if st.Suspended || st.QuotaExhausted || st.LastFailure != "" {
		t.Fatalf("探测成功后状态未恢复: %+v", st)
	}
}

func TestProbeCredentialsClassifiesSuspended(t *testing.T) {
	oldBuildHTTPClient := buildHTTPClient
	buildHTTPClient = func(_ *httpclient.ProxySettings, _ time.Duration) *http.Client {
		return &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			body := `{"message":"Your User ID temporarily is suspended. We've locked your account as a security precaution. To restore access, please contact our support team to verify your identity.","reason":null}`
			return &http.Response{
				StatusCode: http.StatusForbidden,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(body)),
			}, nil
		})}
	}
	defer func() { buildHTTPClient = oldBuildHTTPClient }()

	tm := credential.NewTokenManager(config.DefaultConfig(), []credential.Credential{
		{ID: 1, AuthMethod: "api_key", KiroAPIKey: "ksk_test"},
	}, "", true)
	p := &Provider{
		config:       config.DefaultConfig(),
		tokenManager: tm,
		endpoints: map[string]KiroEndpoint{
			IDEEndpointName: usageURLTestEndpoint{url: "http://probe.test/usage"},
		},
		defaultEndpoint: IDEEndpointName,
	}

	result := p.ProbeCredentials(context.Background(), CredentialProbeOptions{
		IDs:         []int64{1},
		Concurrency: 1,
		Timeout:     5 * time.Second,
	})
	if result.Suspended != 1 {
		t.Fatalf("expected suspended result, got %+v", result)
	}
	st := tm.RuntimeState(0)
	if !st.Suspended {
		t.Fatalf("探测后应标记 suspended: %+v", st)
	}
}

type usageURLTestEndpoint struct {
	testEndpoint
	url string
}

func (e usageURLTestEndpoint) UsageLimitsURL(_ *RequestContext) string { return e.url }
