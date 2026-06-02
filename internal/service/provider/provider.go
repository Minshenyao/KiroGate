package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/anthropics/kiro-api-go/internal/config"
	"github.com/anthropics/kiro-api-go/internal/model"
	"github.com/anthropics/kiro-api-go/internal/platform/httpclient"
	"github.com/anthropics/kiro-api-go/internal/platform/identity"
	"github.com/anthropics/kiro-api-go/internal/platform/logging"
	"github.com/anthropics/kiro-api-go/internal/service/credential"
	"github.com/anthropics/kiro-api-go/internal/service/endpoint"
)

type Config = config.Config
type Credential = credential.Credential
type TokenManager = credential.TokenManager
type PermanentRefreshError = credential.PermanentRefreshError
type KiroEndpoint = endpoint.KiroEndpoint
type RequestContext = endpoint.RequestContext
type KiroRequest = model.KiroRequest

const IDEEndpointName = endpoint.IDEEndpointName
const CLIEndpointName = endpoint.CLIEndpointName

var logger = logging.Logger

var buildHTTPClient = func(proxy *httpclient.ProxySettings, timeout time.Duration) *http.Client {
	return httpclient.Build(proxy, timeout)
}

func NewIdeEndpoint() *endpoint.IdeEndpoint {
	return endpoint.NewIdeEndpoint()
}

func NewCliEndpoint() *endpoint.CliEndpoint {
	return endpoint.NewCliEndpoint()
}

func GenerateMachineID(cfg Config, cred Credential) string {
	return credential.GenerateMachineID(cfg, cred)
}

func newUUID() string {
	return identity.NewUUID()
}

const (
	maxRetriesPerCredential = 3
	maxTotalRetries         = 9
)

type Provider struct {
	config                  Config
	tokenManager            *TokenManager
	endpoints               map[string]KiroEndpoint
	defaultEndpoint         string
	suspendedMu             sync.Mutex
	suspendedRunning        bool
	suspendedLastStartedAt  time.Time
	suspendedLastFinishedAt time.Time
	suspendedLastResult     SuspendedRecoveryResult
}

type CallResult struct {
	Body []byte
}

type UpstreamError struct {
	StatusCode int
	ErrorType  string
	Message    string
}

type upstreamClassification struct {
	Reason         string
	Suspended      bool
	RateLimited    bool
	QuotaExhausted bool
}

func (e *UpstreamError) Error() string {
	return e.Message
}

func NewProvider(cfg Config, tokenManager *TokenManager) *Provider {
	endpoints := map[string]KiroEndpoint{
		IDEEndpointName: NewIdeEndpoint(),
		CLIEndpointName: NewCliEndpoint(),
	}
	def := strings.TrimSpace(cfg.DefaultEndpoint)
	if def == "" {
		def = IDEEndpointName
	}
	if _, ok := endpoints[def]; !ok {
		logger.Fatal("默认端点未注册", "endpoint", def)
	}
	p := &Provider{
		config:          cfg,
		tokenManager:    tokenManager,
		endpoints:       endpoints,
		defaultEndpoint: def,
	}
	p.startSuspendedRecoveryLoop()
	return p
}

// endpointFor 根据凭据选择 endpoint 实现；未指定或未知时回退到默认端点
func (p *Provider) endpointFor(cred *Credential) KiroEndpoint {
	name := strings.TrimSpace(cred.Endpoint)
	if name == "" {
		name = p.defaultEndpoint
	}
	if ep, ok := p.endpoints[name]; ok {
		return ep
	}
	logger.Warn("凭据指定了未知端点，回退默认", "credential_id", cred.ID, "endpoint", name, "fallback", p.defaultEndpoint)
	return p.endpoints[p.defaultEndpoint]
}

func (p *Provider) CallMessages(ctx context.Context, req *KiroRequest, model string) (CallResult, error) {
	initial := p.tokenManager.Candidates(model)
	logger.Info("开始调用上游", "model", model, "candidates", len(initial))
	if len(initial) == 0 {
		return CallResult{}, &UpstreamError{
			StatusCode: http.StatusServiceUnavailable,
			ErrorType:  "service_unavailable",
			Message:    "没有可用凭据",
		}
	}

	maxRetries := len(initial) * maxRetriesPerCredential
	if maxRetries > maxTotalRetries {
		maxRetries = maxTotalRetries
	}

	var lastErr error
	forceRefreshed := map[int64]struct{}{}
	tried := make(map[int]struct{}, len(initial))

	for attempt := 0; attempt < maxRetries; attempt++ {
		current := p.tokenManager.Candidates(model)
		idx := pickNextCandidate(current, tried)
		if idx < 0 {
			break
		}

		cred, token, err := p.tokenManager.Acquire(ctx, idx, p.config.ForceRefreshBeforeRequest)
		if err != nil {
			logger.Warn("获取凭据失败", "credential_index", idx, "err", err)
			lastErr = err
			tried[idx] = struct{}{}
			continue
		}

		body, status, err := p.callOnce(ctx, req, cred, token)
		if err != nil {
			logger.Warn("上游调用异常（网络错误）", "credential_id", cred.ID, "attempt", attempt+1, "err", err)
			lastErr = err
			tried[idx] = struct{}{}
			sleepRetry(ctx, attempt)
			continue
		}

		if status >= 200 && status < 300 {
			p.tokenManager.ClearRuntimeFailure(idx)
			p.tokenManager.MarkSuccess(idx)
			return CallResult{Body: body}, nil
		}

		next, retErr := p.handleNonSuccess(ctx, idx, cred, status, body, attempt, maxRetries, forceRefreshed, false)
		if retErr != nil {
			return CallResult{}, retErr
		}
		if next.terminal {
			return CallResult{}, next.err
		}
		if next.err != nil {
			lastErr = next.err
			tried[idx] = struct{}{}
		}
		if next.stopAll {
			break
		}
		if next.sleep {
			sleepRetry(ctx, attempt)
		}
	}

	if lastErr == nil {
		lastErr = fmt.Errorf("所有凭据均调用失败")
	}
	return CallResult{}, lastErr
}

func (p *Provider) CallMessagesStream(ctx context.Context, req *KiroRequest, model string) (*http.Response, error) {
	initial := p.tokenManager.Candidates(model)
	logger.Info("开始调用上游流式接口", "model", model, "candidates", len(initial))
	if len(initial) == 0 {
		return nil, &UpstreamError{
			StatusCode: http.StatusServiceUnavailable,
			ErrorType:  "service_unavailable",
			Message:    "没有可用凭据",
		}
	}

	maxRetries := len(initial) * maxRetriesPerCredential
	if maxRetries > maxTotalRetries {
		maxRetries = maxTotalRetries
	}

	var lastErr error
	forceRefreshed := map[int64]struct{}{}
	tried := make(map[int]struct{}, len(initial))

	for attempt := 0; attempt < maxRetries; attempt++ {
		current := p.tokenManager.Candidates(model)
		idx := pickNextCandidate(current, tried)
		if idx < 0 {
			break
		}

		cred, token, err := p.tokenManager.Acquire(ctx, idx, p.config.ForceRefreshBeforeRequest)
		if err != nil {
			logger.Warn("获取凭据失败", "credential_index", idx, "err", err)
			lastErr = err
			tried[idx] = struct{}{}
			continue
		}

		resp, err := p.callStreamOnce(ctx, req, cred, token)
		if err != nil {
			logger.Warn("上游流式调用异常（网络错误）", "credential_id", cred.ID, "attempt", attempt+1, "err", err)
			lastErr = err
			tried[idx] = struct{}{}
			sleepRetry(ctx, attempt)
			continue
		}

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			p.tokenManager.ClearRuntimeFailure(idx)
			p.tokenManager.MarkSuccess(idx)
			logger.Info("收到上游流式响应", "credential_id", cred.ID, "status", resp.StatusCode)
			return resp, nil
		}

		body, _ := io.ReadAll(resp.Body)
		status := resp.StatusCode
		resp.Body.Close()

		next, retErr := p.handleNonSuccess(ctx, idx, cred, status, body, attempt, maxRetries, forceRefreshed, true)
		if retErr != nil {
			return nil, retErr
		}
		if next.terminal {
			return nil, next.err
		}
		if next.err != nil {
			lastErr = next.err
			tried[idx] = struct{}{}
		}
		if next.stopAll {
			break
		}
		if next.sleep {
			sleepRetry(ctx, attempt)
		}
	}

	if lastErr == nil {
		lastErr = fmt.Errorf("所有凭据均调用失败")
	}
	return nil, lastErr
}

// pickNextCandidate 从 initial 列表按序返回第一个未尝试过的 idx；全部已试返回 -1。
// handleNonSuccess 成功执行 forceRefresh 后 tried 未标记，循环会命中同一 idx 再试。
func pickNextCandidate(initial []int, tried map[int]struct{}) int {
	for _, idx := range initial {
		if _, ok := tried[idx]; !ok {
			return idx
		}
	}
	return -1
}

// retryDecision 控制 handleNonSuccess 的返回语义
type retryDecision struct {
	terminal bool  // 立即终止重试循环，返回 err
	sleep    bool  // 瞬态错误，下次重试前退避
	stopAll  bool  // 账号被平台封禁等全局风险，终止本次请求对其余候选的继续尝试
	err      error // 当前 attempt 记录的错误（terminal=true 时作为最终 error 返回）
}

// handleNonSuccess 处理非 2xx 响应，决定是切换凭据 / 瞬态重试 / 直接终止
func (p *Provider) handleNonSuccess(
	ctx context.Context,
	idx int,
	cred Credential,
	status int,
	body []byte,
	attempt, maxRetries int,
	forceRefreshed map[int64]struct{},
	isStream bool,
) (retryDecision, error) {
	_ = ctx
	ep := p.endpointFor(&cred)
	switch {
	case status == http.StatusBadRequest:
		return retryDecision{
			terminal: true,
			err: &UpstreamError{
				StatusCode: http.StatusBadRequest,
				ErrorType:  "invalid_request_error",
				Message:    "上游拒绝请求: " + string(body),
			},
		}, nil

	case status == http.StatusPaymentRequired && ep.IsMonthlyRequestLimit(body):
		p.tokenManager.MarkQuotaExhausted(idx, "MONTHLY_REQUEST_COUNT")
		logger.Warn("账号已标记为配额耗尽", "credential_id", cred.ID)
		return retryDecision{err: fmt.Errorf("凭据 #%d 配额已用尽", cred.ID)}, nil

	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		class := classifyUpstreamResponse(status, body)
		if class.Suspended {
			p.tokenManager.MarkSuspended(idx, class.Reason)
			logger.Warn("账号被标记为 suspended", "credential_id", cred.ID, "reason", class.Reason)
		}
		if ep.IsBearerTokenInvalid(body) {
			if _, already := forceRefreshed[cred.ID]; !already {
				forceRefreshed[cred.ID] = struct{}{}
				logger.Warn("bearer token 疑似失效，强制刷新后重试", "credential_id", cred.ID)
				if _, _, rerr := p.tokenManager.ForceRefresh(ctx, idx); rerr == nil {
					return retryDecision{}, nil
				} else {
					logger.Warn("强制刷新失败", "credential_id", cred.ID, "err", rerr)
				}
			}
		}
		if !class.Suspended {
			p.tokenManager.MarkSuspended(idx, "HTTP_"+strconv.Itoa(status))
		}
		return retryDecision{
			err:     fmt.Errorf("凭据 #%d 被上游拒绝 (%d): %s", cred.ID, status, string(body)),
			stopAll: shouldStopAllOnForbidden(status, class),
		}, nil

	case status == http.StatusTooManyRequests:
		// 429 + suspicious activity = 账号级临时风控：仅当前凭据被针对，
		// 冷却较长时间并立即故障转移到其它凭据（受配置开关控制）。
		if p.config.AccountThrottleFailover && ep.IsAccountThrottled(body) {
			cooldown := time.Duration(p.config.AccountThrottleCooldownSeconds) * time.Second
			if cooldown <= 0 {
				cooldown = 30 * time.Minute
			}
			p.tokenManager.MarkRateLimited(idx, cooldown, "ACCOUNT_THROTTLED")
			logger.Warn("账号级风控（suspicious activity），冷却并切换凭据",
				"credential_id", cred.ID, "cooldown", cooldown.String())
			return retryDecision{
				err: fmt.Errorf("凭据 #%d 触发账号级风控 (429)，已冷却 %s 并切换", cred.ID, cooldown.String()),
			}, nil
		}
		// 普通 429（上游过载/限速）：短冷却 + 故障转移 + 退避
		p.tokenManager.MarkRateLimited(idx, 2*time.Minute, "HTTP_429")
		logger.Warn("账号被标记为限流冷却", "credential_id", cred.ID, "cooldown", "2m")
		return retryDecision{
			err:   fmt.Errorf("凭据 #%d 请求过于频繁 (429)", cred.ID),
			sleep: true,
		}, nil

	case status == http.StatusRequestTimeout || status >= 500:
		logger.Warn("上游瞬态错误", "credential_id", cred.ID, "status", status, "attempt", attempt+1)
		return retryDecision{
			err:   fmt.Errorf("上游瞬态错误 %d: %s", status, string(body)),
			sleep: true,
		}, nil

	case status >= 400 && status < 500:
		return retryDecision{
			terminal: true,
			err: &UpstreamError{
				StatusCode: status,
				ErrorType:  "api_error",
				Message:    fmt.Sprintf("上游返回 %d: %s", status, string(body)),
			},
		}, nil

	default:
		logger.Warn("未知上游错误", "credential_id", cred.ID, "status", status, "attempt", attempt+1)
		return retryDecision{
			err:   fmt.Errorf("上游返回 %d: %s", status, string(body)),
			sleep: true,
		}, nil
	}
}

// retryDelay 指数退避 + 少量抖动
func retryDelay(attempt int) time.Duration {
	const baseMs = 200
	const maxMs = 2000
	shift := attempt
	if shift > 6 {
		shift = 6
	}
	backoff := baseMs << shift
	if backoff > maxMs {
		backoff = maxMs
	}
	jitterMax := backoff / 4
	if jitterMax < 1 {
		jitterMax = 1
	}
	jitter := rand.Intn(jitterMax + 1)
	return time.Duration(backoff+jitter) * time.Millisecond
}

func sleepRetry(ctx context.Context, attempt int) {
	d := retryDelay(attempt)
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

func shouldStopAllOnForbidden(status int, class upstreamClassification) bool {
	return status == http.StatusForbidden && class.Suspended
}

func (p *Provider) callOnce(ctx context.Context, req *KiroRequest, cred Credential, token string) ([]byte, int, error) {
	ep := p.endpointFor(&cred)
	machineID := GenerateMachineID(p.config, cred)
	rctx := &RequestContext{
		Credentials: &cred,
		Token:       token,
		MachineID:   machineID,
		Config:      &p.config,
	}

	reqCopy := *req
	payload, err := json.Marshal(reqCopy)
	if err != nil {
		return nil, 0, err
	}
	payload = ep.TransformAPIBody(payload, rctx)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, ep.APIURL(rctx), bytes.NewReader(payload))
	if err != nil {
		return nil, 0, err
	}
	httpReq.Header.Set("Content-Type", ep.ContentType())
	ep.DecorateAPI(httpReq, rctx)

	client := buildHTTPClient(cred.EffectiveProxy(p.config), 12*time.Minute)
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, 0, err
	}
	return body, resp.StatusCode, nil
}

func (p *Provider) callStreamOnce(ctx context.Context, req *KiroRequest, cred Credential, token string) (*http.Response, error) {
	ep := p.endpointFor(&cred)
	machineID := GenerateMachineID(p.config, cred)
	rctx := &RequestContext{
		Credentials: &cred,
		Token:       token,
		MachineID:   machineID,
		Config:      &p.config,
	}

	reqCopy := *req
	payload, err := json.Marshal(reqCopy)
	if err != nil {
		return nil, err
	}
	payload = ep.TransformAPIBody(payload, rctx)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, ep.APIURL(rctx), bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", ep.ContentType())
	ep.DecorateAPI(httpReq, rctx)

	client := buildHTTPClient(cred.EffectiveProxy(p.config), 12*time.Minute)
	return client.Do(httpReq)
}
