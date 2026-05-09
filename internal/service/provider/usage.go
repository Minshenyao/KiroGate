package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type UsageLimits struct {
	SubscriptionTitle string  `json:"subscriptionTitle,omitempty"`
	CurrentUsage      float64 `json:"currentUsage"`
	UsageLimit        float64 `json:"usageLimit"`
	Remaining         float64 `json:"remaining"`
	UsagePercentage   float64 `json:"usagePercentage"`
	NextResetAt       float64 `json:"nextResetAt,omitempty"`
}

type usageLimitsRaw struct {
	NextDateReset    *float64 `json:"nextDateReset"`
	SubscriptionInfo *struct {
		SubscriptionTitle *string `json:"subscriptionTitle"`
	} `json:"subscriptionInfo"`
	UsageBreakdownList []struct {
		CurrentUsageWithPrecision float64  `json:"currentUsageWithPrecision"`
		UsageLimitWithPrecision   float64  `json:"usageLimitWithPrecision"`
		NextDateReset             *float64 `json:"nextDateReset"`
		Bonuses                   []struct {
			CurrentUsage float64 `json:"currentUsage"`
			UsageLimit   float64 `json:"usageLimit"`
			Status       *string `json:"status"`
		} `json:"bonuses"`
		FreeTrialInfo *struct {
			CurrentUsageWithPrecision float64 `json:"currentUsageWithPrecision"`
			UsageLimitWithPrecision   float64 `json:"usageLimitWithPrecision"`
			FreeTrialStatus           *string `json:"freeTrialStatus"`
		} `json:"freeTrialInfo"`
	} `json:"usageBreakdownList"`
}

func (p *Provider) FetchUsageLimits(ctx context.Context, id int64) (*UsageLimits, error) {
	cred, token, err := p.credentialToken(ctx, id, false)
	if err != nil {
		return nil, err
	}

	body, status, err := p.fetchUsageLimitsRaw(ctx, cred, token)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("getUsageLimits 失败 %d: %s", status, string(body))
	}

	return parseUsageLimits(body)
}

func (p *Provider) credentialToken(ctx context.Context, id int64, forceRefresh bool) (Credential, string, error) {
	cred, ok := p.tokenManager.GetCredentialByID(id)
	if !ok {
		return Credential{}, "", fmt.Errorf("凭据不存在: %d", id)
	}
	idx := p.tokenManager.IndexByID(id)
	if cred.IsAPIKeyCredential() {
		if strings.TrimSpace(cred.KiroAPIKey) == "" {
			return Credential{}, "", fmt.Errorf("API Key 凭据缺少 kiroApiKey")
		}
		return cred, cred.KiroAPIKey, nil
	}
	if idx < 0 {
		return Credential{}, "", fmt.Errorf("凭据不存在: %d", id)
	}

	var token string
	var err error
	if forceRefresh {
		cred, err = p.tokenManager.ForceRefreshByID(ctx, id)
		if err != nil {
			return Credential{}, "", err
		}
		token = cred.AccessToken
	} else {
		_, token, err = p.tokenManager.Acquire(ctx, idx, false)
		if err != nil {
			return Credential{}, "", err
		}
		// Acquire 可能已刷新过凭据
		if refreshed, ok := p.tokenManager.GetCredentialByID(id); ok {
			cred = refreshed
		}
	}
	if strings.TrimSpace(token) == "" {
		return Credential{}, "", fmt.Errorf("凭据缺少 access token")
	}
	return cred, token, nil
}

func (p *Provider) fetchUsageLimitsRaw(ctx context.Context, cred Credential, token string) ([]byte, int, error) {
	machineID := GenerateMachineID(p.config, cred)
	ep := p.endpointFor(&cred)
	rctx := &RequestContext{
		Credentials: &cred,
		Token:       token,
		MachineID:   machineID,
		Config:      &p.config,
	}
	u := ep.UsageLimitsURL(rctx)
	if strings.TrimSpace(cred.ProfileARN) != "" {
		u += "&profileArn=" + url.QueryEscape(cred.ProfileARN)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	ep.DecorateAPI(req, rctx)

	client := buildHTTPClient(cred.EffectiveProxy(p.config), 60*time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	return body, resp.StatusCode, nil
}

func parseUsageLimits(body []byte) (*UsageLimits, error) {
	var raw usageLimitsRaw
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}

	out := &UsageLimits{}
	if raw.SubscriptionInfo != nil && raw.SubscriptionInfo.SubscriptionTitle != nil {
		out.SubscriptionTitle = *raw.SubscriptionInfo.SubscriptionTitle
	}
	if len(raw.UsageBreakdownList) > 0 {
		bd := raw.UsageBreakdownList[0]
		out.CurrentUsage = bd.CurrentUsageWithPrecision
		out.UsageLimit = bd.UsageLimitWithPrecision
		if bd.FreeTrialInfo != nil && bd.FreeTrialInfo.FreeTrialStatus != nil && *bd.FreeTrialInfo.FreeTrialStatus == "ACTIVE" {
			out.CurrentUsage += bd.FreeTrialInfo.CurrentUsageWithPrecision
			out.UsageLimit += bd.FreeTrialInfo.UsageLimitWithPrecision
		}
		for _, b := range bd.Bonuses {
			if b.Status != nil && *b.Status == "ACTIVE" {
				out.CurrentUsage += b.CurrentUsage
				out.UsageLimit += b.UsageLimit
			}
		}
		if bd.NextDateReset != nil {
			out.NextResetAt = *bd.NextDateReset
		}
	}
	if raw.NextDateReset != nil && out.NextResetAt == 0 {
		out.NextResetAt = *raw.NextDateReset
	}
	if out.UsageLimit > 0 {
		out.Remaining = out.UsageLimit - out.CurrentUsage
		out.UsagePercentage = (out.CurrentUsage / out.UsageLimit) * 100.0
	}
	return out, nil
}
