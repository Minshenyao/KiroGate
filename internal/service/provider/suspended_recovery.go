package provider

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"
)

const (
	suspendedRecoveryRecovered      = "recovered"
	suspendedRecoveryStillSuspended = "still_suspended"
	suspendedRecoveryQuotaExhausted = "quota_exhausted"
	suspendedRecoveryFailed         = "failed"
)

type SuspendedRecoveryResult struct {
	Checked        int                     `json:"checked"`
	Recovered      int                     `json:"recovered"`
	StillSuspended int                     `json:"stillSuspended"`
	QuotaExhausted int                     `json:"quotaExhausted"`
	Failed         int                     `json:"failed"`
	Running        bool                    `json:"running,omitempty"`
	Message        string                  `json:"message,omitempty"`
	Items          []SuspendedRecoveryItem `json:"items,omitempty"`
}

type SuspendedRecoveryItem struct {
	ID      int64  `json:"id"`
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
}

type SuspendedRecoveryStatus struct {
	Running        bool
	LastStartedAt  time.Time
	LastFinishedAt time.Time
	Checked        int
	Recovered      int
	StillSuspended int
	QuotaExhausted int
	Failed         int
}

func (p *Provider) startSuspendedRecoveryLoop() {
	go func() {
		ticker := time.NewTicker(p.suspendedRecoveryInterval())
		defer ticker.Stop()
		for range ticker.C {
			result := p.recoverDueSuspendedCredentials(context.Background())
			if result.Checked == 0 {
				continue
			}
			logger.Info("挂起凭据自动检测完成",
				"checked", result.Checked,
				"recovered", result.Recovered,
				"still_suspended", result.StillSuspended,
				"quota_exhausted", result.QuotaExhausted,
				"failed", result.Failed,
			)
		}
	}()
}

func (p *Provider) RecoverSuspendedCredentials(ctx context.Context) (result SuspendedRecoveryResult) {
	return p.runSuspendedRecovery(ctx, p.tokenManager.SuspendedCredentialIDs())
}

func (p *Provider) recoverDueSuspendedCredentials(ctx context.Context) (result SuspendedRecoveryResult) {
	return p.runSuspendedRecovery(ctx, p.tokenManager.DueSuspendedCredentialIDs(time.Now()))
}

func (p *Provider) runSuspendedRecovery(ctx context.Context, ids []int64) (result SuspendedRecoveryResult) {
	result = SuspendedRecoveryResult{
		Checked: len(ids),
		Items:   make([]SuspendedRecoveryItem, 0, len(ids)),
	}
	if len(ids) == 0 {
		return result
	}

	if !p.beginSuspendedRecovery() {
		return SuspendedRecoveryResult{
			Running: true,
			Message: "已有挂起检测正在运行",
		}
	}
	defer func() {
		p.endSuspendedRecovery(result)
	}()

	logger.Info("开始检测挂起凭据可用性", "count", len(ids))
	sem := make(chan struct{}, p.suspendedRecoveryWorkers())
	items := make(chan SuspendedRecoveryItem, len(ids))
	var wg sync.WaitGroup
	for _, id := range ids {
		id := id
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()

			probeCtx, cancel := context.WithTimeout(ctx, p.suspendedRecoveryTimeout())
			item := p.recoverSuspendedCredential(probeCtx, id)
			cancel()
			if item.Status == suspendedRecoveryFailed {
				logger.Warn("挂起凭据可用性检测失败", "credential_id", id, "err", item.Message)
			}
			if item.Status == suspendedRecoveryRecovered {
				logger.Info("挂起凭据已恢复可用", "credential_id", id)
			}
			items <- item
		}()
	}
	wg.Wait()
	close(items)

	for item := range items {
		result.Items = append(result.Items, item)
		switch item.Status {
		case suspendedRecoveryRecovered:
			result.Recovered++
		case suspendedRecoveryStillSuspended:
			result.StillSuspended++
		case suspendedRecoveryQuotaExhausted:
			result.QuotaExhausted++
		case suspendedRecoveryFailed:
			result.Failed++
		}
	}
	return result
}

func (p *Provider) suspendedRecoveryInterval() time.Duration {
	seconds := p.config.SuspendedRecoveryIntervalSeconds
	if seconds <= 0 {
		seconds = 300
	}
	if seconds < 60 {
		seconds = 60
	}
	return time.Duration(seconds) * time.Second
}

func (p *Provider) suspendedRecoveryTimeout() time.Duration {
	seconds := p.config.SuspendedRecoveryTimeoutSeconds
	if seconds <= 0 {
		seconds = 70
	}
	if seconds < 5 {
		seconds = 5
	}
	if seconds > 300 {
		seconds = 300
	}
	return time.Duration(seconds) * time.Second
}

func (p *Provider) suspendedRecoveryWorkers() int {
	workers := p.config.SuspendedRecoveryWorkers
	if workers <= 0 {
		return 8
	}
	if workers > 64 {
		return 64
	}
	return workers
}

func (p *Provider) beginSuspendedRecovery() bool {
	p.suspendedMu.Lock()
	defer p.suspendedMu.Unlock()
	if p.suspendedRunning {
		return false
	}
	p.suspendedRunning = true
	p.suspendedLastStartedAt = time.Now()
	return true
}

func (p *Provider) endSuspendedRecovery(result SuspendedRecoveryResult) {
	p.suspendedMu.Lock()
	p.suspendedRunning = false
	p.suspendedLastFinishedAt = time.Now()
	summary := result
	summary.Items = nil
	p.suspendedLastResult = summary
	p.suspendedMu.Unlock()
}

func (p *Provider) SuspendedRecoveryStatus() SuspendedRecoveryStatus {
	p.suspendedMu.Lock()
	defer p.suspendedMu.Unlock()
	return SuspendedRecoveryStatus{
		Running:        p.suspendedRunning,
		LastStartedAt:  p.suspendedLastStartedAt,
		LastFinishedAt: p.suspendedLastFinishedAt,
		Checked:        p.suspendedLastResult.Checked,
		Recovered:      p.suspendedLastResult.Recovered,
		StillSuspended: p.suspendedLastResult.StillSuspended,
		QuotaExhausted: p.suspendedLastResult.QuotaExhausted,
		Failed:         p.suspendedLastResult.Failed,
	}
}

func (p *Provider) recoverSuspendedCredential(ctx context.Context, id int64) SuspendedRecoveryItem {
	defer p.tokenManager.MarkSuspendedCheckedByID(id)

	cred, body, status, err := p.probeUsageLimits(ctx, id, false)
	if err != nil {
		p.tokenManager.DeferSuspendedRecoveryByID(id)
		return SuspendedRecoveryItem{ID: id, Status: suspendedRecoveryFailed, Message: err.Error()}
	}
	ep := p.endpointFor(&cred)

	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		if ep.IsBearerTokenInvalid(body) && !cred.IsAPIKeyCredential() {
			cred, body, status, err = p.probeUsageLimits(ctx, id, true)
			if err != nil {
				p.tokenManager.DeferSuspendedRecoveryByID(id)
				return SuspendedRecoveryItem{ID: id, Status: suspendedRecoveryFailed, Message: err.Error()}
			}
		}
	}

	statusText, err := p.handleSuspendedProbeResult(id, cred, body, status)
	item := SuspendedRecoveryItem{ID: id, Status: statusText}
	if err != nil {
		item.Status = suspendedRecoveryFailed
		item.Message = err.Error()
	}
	return item
}

func (p *Provider) handleSuspendedProbeResult(id int64, cred Credential, body []byte, status int) (string, error) {
	ep := p.endpointFor(&cred)

	if status >= 200 && status < 300 {
		usage, err := parseUsageLimits(body)
		if err == nil && usage.UsageLimit > 0 && usage.Remaining <= 0 {
			if p.tokenManager.MarkQuotaExhaustedByID(id, "MONTHLY_REQUEST_COUNT") {
				logger.Info("挂起凭据已解除挂起，但月度配额耗尽", "credential_id", id)
			}
			return suspendedRecoveryQuotaExhausted, nil
		}
		if p.tokenManager.RecoverSuspendedByID(id) {
			return suspendedRecoveryRecovered, nil
		}
		return suspendedRecoveryStillSuspended, nil
	}

	class := classifyUpstreamResponse(status, body)
	if class.Suspended {
		logger.Debug("挂起凭据仍处于 suspended 状态", "credential_id", id, "reason", class.Reason)
		p.tokenManager.DeferSuspendedRecoveryByID(id)
		return suspendedRecoveryStillSuspended, nil
	}
	if class.QuotaExhausted || (status == http.StatusPaymentRequired && ep.IsMonthlyRequestLimit(body)) {
		if p.tokenManager.MarkQuotaExhaustedByID(id, "MONTHLY_REQUEST_COUNT") {
			logger.Info("挂起凭据已解除挂起，但月度配额耗尽", "credential_id", id)
		}
		return suspendedRecoveryQuotaExhausted, nil
	}

	p.tokenManager.DeferSuspendedRecoveryByID(id)
	return suspendedRecoveryFailed, fmt.Errorf("上游返回 %d: %s", status, string(body))
}

func (p *Provider) probeUsageLimits(ctx context.Context, id int64, forceRefresh bool) (Credential, []byte, int, error) {
	cred, token, err := p.credentialToken(ctx, id, forceRefresh)
	if err != nil {
		return Credential{}, nil, 0, err
	}
	body, status, err := p.fetchUsageLimitsRaw(ctx, cred, token)
	if err != nil {
		return Credential{}, nil, 0, err
	}
	return cred, body, status, nil
}
