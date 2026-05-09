package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	probeStatusAvailable      = "available"
	probeStatusSuspended      = "suspended"
	probeStatusQuotaExhausted = "quota_exhausted"
	probeStatusRateLimited    = "rate_limited"
	probeStatusInvalid        = "invalid"
	probeStatusFailed         = "failed"
)

type CredentialProbeOptions struct {
	IDs           []int64
	ForceRefresh  bool
	Concurrency   int
	Timeout       time.Duration
	IncludeManual bool
}

type CredentialProbeResult struct {
	Checked        int                   `json:"checked"`
	Available      int                   `json:"available"`
	Suspended      int                   `json:"suspended"`
	QuotaExhausted int                   `json:"quotaExhausted"`
	RateLimited    int                   `json:"rateLimited"`
	Invalid        int                   `json:"invalid"`
	Failed         int                   `json:"failed"`
	DurationMS     int64                 `json:"durationMs"`
	Items          []CredentialProbeItem `json:"items"`
}

type CredentialProbeItem struct {
	ID                int64   `json:"id"`
	Status            string  `json:"status"`
	Message           string  `json:"message,omitempty"`
	HTTPStatus        int     `json:"httpStatus,omitempty"`
	SubscriptionTitle string  `json:"subscriptionTitle,omitempty"`
	CurrentUsage      float64 `json:"currentUsage,omitempty"`
	UsageLimit        float64 `json:"usageLimit,omitempty"`
	Remaining         float64 `json:"remaining,omitempty"`
}

func (p *Provider) ProbeCredentials(ctx context.Context, opts CredentialProbeOptions) CredentialProbeResult {
	start := time.Now()
	ids := opts.IDs
	if len(ids) == 0 {
		ids = p.probeCandidateIDs(opts.IncludeManual)
	}

	result := CredentialProbeResult{
		Checked: len(ids),
		Items:   make([]CredentialProbeItem, 0, len(ids)),
	}
	if len(ids) == 0 {
		return result
	}

	workers := opts.Concurrency
	if workers <= 0 {
		workers = 8
	}
	if workers > 64 {
		workers = 64
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}

	jobs := make(chan int64, len(ids))
	items := make(chan CredentialProbeItem, len(ids))
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := range jobs {
				probeCtx, cancel := context.WithTimeout(ctx, timeout)
				item := p.probeCredential(probeCtx, id, opts.ForceRefresh)
				cancel()
				items <- item
			}
		}()
	}
	for _, id := range ids {
		jobs <- id
	}
	close(jobs)
	wg.Wait()
	close(items)

	for item := range items {
		result.Items = append(result.Items, item)
		switch item.Status {
		case probeStatusAvailable:
			result.Available++
		case probeStatusSuspended:
			result.Suspended++
		case probeStatusQuotaExhausted:
			result.QuotaExhausted++
		case probeStatusRateLimited:
			result.RateLimited++
		case probeStatusInvalid:
			result.Invalid++
		default:
			result.Failed++
		}
	}
	p.tokenManager.PersistCredentials()
	result.DurationMS = time.Since(start).Milliseconds()
	return result
}

func (p *Provider) probeCandidateIDs(includeManual bool) []int64 {
	creds, _, _, _ := p.tokenManager.ListSnapshot()
	ids := make([]int64, 0, len(creds))
	for _, cred := range creds {
		if cred.ID <= 0 {
			continue
		}
		if cred.Disabled && !includeManual {
			if !isProbeRecoverableDisabledReason(cred.DisabledReason) {
				continue
			}
		}
		ids = append(ids, cred.ID)
	}
	return ids
}

func isProbeRecoverableDisabledReason(reason string) bool {
	switch strings.TrimSpace(reason) {
	case "", "too_many_failures", "invalid_grant":
		return true
	default:
		return false
	}
}

func (p *Provider) probeCredential(ctx context.Context, id int64, forceRefresh bool) CredentialProbeItem {
	item := CredentialProbeItem{ID: id}

	cred, body, status, err := p.probeUsageLimits(ctx, id, forceRefresh)
	if err != nil {
		return classifyProbeError(item, err)
	}
	item.HTTPStatus = status

	ep := p.endpointFor(&cred)
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		if ep.IsBearerTokenInvalid(body) && !cred.IsAPIKeyCredential() && !forceRefresh {
			return p.probeCredential(ctx, id, true)
		}
	}

	switch {
	case status >= 200 && status < 300:
		usage, perr := parseUsageLimits(body)
		if perr != nil {
			item.Status = probeStatusFailed
			item.Message = perr.Error()
			return item
		}
		item.SubscriptionTitle = usage.SubscriptionTitle
		item.CurrentUsage = usage.CurrentUsage
		item.UsageLimit = usage.UsageLimit
		item.Remaining = usage.Remaining
		if usage.UsageLimit > 0 && usage.Remaining <= 0 {
			item.Status = probeStatusQuotaExhausted
			item.Message = "月度配额已用尽"
			p.tokenManager.MarkQuotaExhaustedByID(id, "MONTHLY_REQUEST_COUNT")
			return item
		}
		item.Status = probeStatusAvailable
		item.Message = "可用"
		p.tokenManager.MarkHealthyByID(id, usage.SubscriptionTitle)
		if idx := p.tokenManager.IndexByID(id); idx >= 0 {
			p.tokenManager.ClearRuntimeFailure(idx)
		}
		return item

	case status == http.StatusTooManyRequests:
		item.Status = probeStatusRateLimited
		item.Message = "请求过于频繁"
		p.tokenManager.MarkRateLimitedByID(id, 2*time.Minute, "HTTP_429")
		return item
	}

	class := classifyUpstreamResponse(status, body)
	switch {
	case class.Suspended:
		item.Status = probeStatusSuspended
		item.Message = class.Reason
		if idx := p.tokenManager.IndexByID(id); idx >= 0 {
			p.tokenManager.MarkSuspended(idx, class.Reason)
		}
	case class.QuotaExhausted || (status == http.StatusPaymentRequired && ep.IsMonthlyRequestLimit(body)):
		item.Status = probeStatusQuotaExhausted
		item.Message = "月度配额已用尽"
		p.tokenManager.MarkQuotaExhaustedByID(id, "MONTHLY_REQUEST_COUNT")
	case status == http.StatusUnauthorized:
		item.Status = probeStatusInvalid
		item.Message = fmt.Sprintf("上游返回 %d", status)
	case status == http.StatusForbidden:
		item.Status = probeStatusFailed
		item.Message = fmt.Sprintf("上游返回 %d: %s", status, string(body))
		if idx := p.tokenManager.IndexByID(id); idx >= 0 {
			p.tokenManager.MarkSuspended(idx, "HTTP_403")
		}
	default:
		item.Status = probeStatusFailed
		item.Message = fmt.Sprintf("上游返回 %d: %s", status, string(body))
		if idx := p.tokenManager.IndexByID(id); idx >= 0 {
			p.tokenManager.MarkFailureIncrement(idx)
		}
	}

	return item
}

func classifyProbeError(item CredentialProbeItem, err error) CredentialProbeItem {
	item.Message = err.Error()
	var permanent *PermanentRefreshError
	switch {
	case errors.As(err, &permanent):
		item.Status = probeStatusInvalid
	case strings.Contains(item.Message, "缺少 refreshToken"),
		strings.Contains(item.Message, "缺少 access token"),
		strings.Contains(item.Message, "凭据不存在"),
		strings.Contains(item.Message, "缺少 kiroApiKey"):
		item.Status = probeStatusInvalid
	default:
		item.Status = probeStatusFailed
	}
	return item
}
