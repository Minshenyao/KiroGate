package tokens

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/anthropics/kiro-api-go/internal/config"
	"github.com/anthropics/kiro-api-go/internal/model"
	"github.com/anthropics/kiro-api-go/internal/platform/httpclient"
	"github.com/anthropics/kiro-api-go/internal/platform/logging"
)

type remoteCountTokensConfig struct {
	url      string
	apiKey   string
	authType string
	proxy    *httpclient.ProxySettings
}

func InstallRemoteCountTokens(cfg config.Config) {
	url := strings.TrimSpace(cfg.CountTokensAPIURL)
	if url == "" {
		externalCountTokens = nil
		return
	}

	c := &remoteCountTokensConfig{
		url:      url,
		apiKey:   strings.TrimSpace(cfg.CountTokensAPIKey),
		authType: strings.ToLower(strings.TrimSpace(cfg.CountTokensAuthType)),
	}
	if c.authType == "" {
		c.authType = "x-api-key"
	}
	if strings.TrimSpace(cfg.ProxyURL) != "" {
		c.proxy = &httpclient.ProxySettings{
			URL:      strings.TrimSpace(cfg.ProxyURL),
			Username: strings.TrimSpace(cfg.ProxyUsername),
			Password: strings.TrimSpace(cfg.ProxyPassword),
		}
	}

	externalCountTokens = func(modelName string, system model.SystemMessages, messages []model.Message, tools []model.AnthropicTool) (int, bool) {
		n, err := c.call(modelName, system, messages, tools)
		if err != nil {
			logging.Logger.Warn("外部 count_tokens 调用失败，回退本地估算", "err", err)
			return 0, false
		}
		return n, true
	}
	logging.Logger.Info("已启用外部 count_tokens API", "url", url, "auth", c.authType)
}

func (c *remoteCountTokensConfig) call(modelName string, system model.SystemMessages, messages []model.Message, tools []model.AnthropicTool) (int, error) {
	payload := model.CountTokensRequest{
		Model:    modelName,
		System:   system,
		Messages: messages,
		Tools:    tools,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.apiKey != "" {
		if c.authType == "bearer" {
			req.Header.Set("Authorization", "Bearer "+c.apiKey)
		} else {
			req.Header.Set("x-api-key", c.apiKey)
		}
	}

	client := httpclient.Build(c.proxy, 30*time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		respBody, _ := io.ReadAll(resp.Body)
		return 0, fmt.Errorf("远程 count_tokens 返回 %d: %s", resp.StatusCode, string(respBody))
	}

	var out model.CountTokensResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return 0, err
	}
	if out.InputTokens < 0 {
		return 0, fmt.Errorf("远程 count_tokens 返回非法值: %d", out.InputTokens)
	}
	return out.InputTokens, nil
}
