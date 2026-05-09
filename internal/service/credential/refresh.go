package credential

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/anthropics/kiro-api-go/internal/platform/httpclient"
	"github.com/anthropics/kiro-api-go/internal/platform/identity"
)

// truncateForLog 限制上游响应体在日志/错误中的长度，避免 token 等敏感内容无限扩散。
func truncateForLog(body []byte) string {
	const max = 512
	if len(body) <= max {
		return string(body)
	}
	return string(body[:max]) + "...[truncated]"
}

func refreshSocialToken(ctx context.Context, cfg Config, cred Credential) (Credential, error) {
	region := cred.EffectiveAuthRegion(cfg)
	host := fmt.Sprintf("prod.%s.auth.desktop.kiro.dev", region)
	url := fmt.Sprintf("https://%s/refreshToken", host)
	machineID := GenerateMachineID(cfg, cred)

	body, _ := json.Marshal(map[string]string{
		"refreshToken": cred.RefreshToken,
	})

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return cred, err
	}

	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept-Encoding", "gzip, compress, deflate, br")
	req.Header.Set("User-Agent", fmt.Sprintf("KiroIDE-%s-%s", cfg.KiroVersion, machineID))
	req.Header.Set("host", host)

	logger.Debug("refreshSocialToken", "credential_id", cred.ID, "region", region)
	client := httpclient.Build(cred.EffectiveProxy(cfg), 60*time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return cred, err
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		bodyText := string(respBody)
		if resp.StatusCode == http.StatusBadRequest &&
			strings.Contains(bodyText, "\"invalid_grant\"") &&
			strings.Contains(bodyText, "Invalid refresh token provided") {
			return cred, &PermanentRefreshError{Message: "Social refreshToken 已失效: " + truncateForLog(respBody)}
		}
		return cred, fmt.Errorf("Social Token 刷新失败: %d %s", resp.StatusCode, truncateForLog(respBody))
	}

	var out struct {
		AccessToken  string `json:"accessToken"`
		RefreshToken string `json:"refreshToken"`
		ProfileARN   string `json:"profileArn"`
		ExpiresIn    int64  `json:"expiresIn"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil {
		return cred, err
	}

	cred.AccessToken = out.AccessToken
	if strings.TrimSpace(out.RefreshToken) != "" {
		cred.RefreshToken = out.RefreshToken
	}
	if strings.TrimSpace(out.ProfileARN) != "" {
		cred.ProfileARN = out.ProfileARN
	}
	if out.ExpiresIn > 0 {
		cred.ExpiresAt = time.Now().UTC().Add(time.Duration(out.ExpiresIn) * time.Second).Format(time.RFC3339)
	}
	return cred, nil
}

func refreshIDCToken(ctx context.Context, cfg Config, cred Credential) (Credential, error) {
	if strings.TrimSpace(cred.ClientID) == "" || strings.TrimSpace(cred.ClientSecret) == "" {
		return cred, fmt.Errorf("IdC 刷新需要 clientId 和 clientSecret")
	}

	region := cred.EffectiveAuthRegion(cfg)
	host := fmt.Sprintf("oidc.%s.amazonaws.com", region)
	url := fmt.Sprintf("https://%s/token", host)
	logger.Debug("refreshIDCToken", "credential_id", cred.ID, "region", region)

	body, _ := json.Marshal(map[string]string{
		"clientId":     cred.ClientID,
		"clientSecret": cred.ClientSecret,
		"refreshToken": cred.RefreshToken,
		"grantType":    "refresh_token",
	})

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return cred, err
	}

	req.Header.Set("content-type", "application/json")
	req.Header.Set("x-amz-user-agent", "aws-sdk-js/3.980.0 KiroIDE")
	req.Header.Set("user-agent", fmt.Sprintf("aws-sdk-js/3.980.0 ua/2.1 os/%s lang/js md/nodejs#%s api/sso-oidc#3.980.0 m/E KiroIDE", cfg.SystemVersion, cfg.NodeVersion))
	req.Header.Set("host", host)
	req.Header.Set("amz-sdk-invocation-id", identity.NewUUID())
	req.Header.Set("amz-sdk-request", "attempt=1; max=4")

	client := httpclient.Build(cred.EffectiveProxy(cfg), 60*time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return cred, err
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		bodyText := string(respBody)
		if resp.StatusCode == http.StatusBadRequest &&
			strings.Contains(bodyText, "\"invalid_grant\"") &&
			strings.Contains(bodyText, "Invalid refresh token provided") {
			return cred, &PermanentRefreshError{Message: "IdC refreshToken 已失效: " + truncateForLog(respBody)}
		}
		return cred, fmt.Errorf("IdC Token 刷新失败: %d %s", resp.StatusCode, truncateForLog(respBody))
	}

	var out struct {
		AccessToken  string `json:"accessToken"`
		RefreshToken string `json:"refreshToken"`
		ExpiresIn    int64  `json:"expiresIn"`
		ProfileARN   string `json:"profileArn"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil {
		return cred, err
	}

	cred.AccessToken = out.AccessToken
	if strings.TrimSpace(out.RefreshToken) != "" {
		cred.RefreshToken = out.RefreshToken
	}
	if strings.TrimSpace(out.ProfileARN) != "" {
		cred.ProfileARN = out.ProfileARN
	}
	if out.ExpiresIn > 0 {
		cred.ExpiresAt = time.Now().UTC().Add(time.Duration(out.ExpiresIn) * time.Second).Format(time.RFC3339)
	}
	return cred, nil
}
