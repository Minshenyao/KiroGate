package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

type McpRequest struct {
	ID      string    `json:"id"`
	JsonRPC string    `json:"jsonrpc"`
	Method  string    `json:"method"`
	Params  McpParams `json:"params"`
}

type McpParams struct {
	Name      string       `json:"name"`
	Arguments McpArguments `json:"arguments"`
}

type McpArguments struct {
	Query string `json:"query"`
}

type McpResponse struct {
	Error   *McpError  `json:"error,omitempty"`
	ID      string     `json:"id"`
	JsonRPC string     `json:"jsonrpc"`
	Result  *McpResult `json:"result,omitempty"`
}

type McpError struct {
	Code    int    `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
}

type McpResult struct {
	Content []McpContent `json:"content"`
	IsError bool         `json:"isError"`
}

type McpContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func (p *Provider) CallMcp(ctx context.Context, req *McpRequest) (*McpResponse, error) {
	candidates := p.tokenManager.Candidates("")
	if len(candidates) == 0 {
		return nil, &UpstreamError{
			StatusCode: http.StatusServiceUnavailable,
			ErrorType:  "service_unavailable",
			Message:    "没有可用凭据",
		}
	}

	maxRetries := len(candidates) * maxRetriesPerCredential
	if maxRetries > maxTotalRetries {
		maxRetries = maxTotalRetries
	}

	var lastErr error
	for attempt := 0; attempt < maxRetries; attempt++ {
		current := p.tokenManager.Candidates("")
		if len(current) == 0 {
			break
		}
		idx := current[0]

		cred, token, err := p.tokenManager.Acquire(ctx, idx, p.config.ForceRefreshBeforeRequest)
		if err != nil {
			lastErr = err
			continue
		}

		resp, err := p.callMcpOnce(ctx, req, cred, token)
		if err != nil {
			lastErr = err
			sleepRetry(ctx, attempt)
			continue
		}
		p.tokenManager.ClearRuntimeFailure(idx)

		if resp.Error != nil {
			return nil, fmt.Errorf("MCP error %d: %s", resp.Error.Code, resp.Error.Message)
		}
		return resp, nil
	}

	if lastErr == nil {
		lastErr = fmt.Errorf("MCP 调用所有凭据均失败")
	}
	return nil, lastErr
}

func (p *Provider) callMcpOnce(ctx context.Context, req *McpRequest, cred Credential, token string) (*McpResponse, error) {
	ep := p.endpointFor(&cred)
	machineID := GenerateMachineID(p.config, cred)
	rctx := &RequestContext{
		Credentials: &cred,
		Token:       token,
		MachineID:   machineID,
		Config:      &p.config,
	}

	payload, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, ep.McpURL(rctx), strings.NewReader(string(payload)))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	ep.DecorateMcp(httpReq, rctx)

	client := buildHTTPClient(cred.EffectiveProxy(p.config), 2*time.Minute)
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var mcpResp McpResponse
	if err := json.NewDecoder(resp.Body).Decode(&mcpResp); err != nil {
		return nil, fmt.Errorf("MCP 响应解析失败 (status %d): %w", resp.StatusCode, err)
	}

	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("MCP 请求失败: %d", resp.StatusCode)
	}
	return &mcpResp, nil
}
