package admin

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/anthropics/kiro-api-go/internal/platform/respond"
	"github.com/anthropics/kiro-api-go/internal/service/credential"
	"github.com/anthropics/kiro-api-go/internal/service/provider"
)

type AdminState struct {
	apiKey       string
	tokenManager *credential.TokenManager
	provider     *provider.Provider
}

type adminSuccess struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
}

type adminCredentialItem struct {
	ID                  int64  `json:"id"`
	Priority            int    `json:"priority"`
	Disabled            bool   `json:"disabled"`
	FailureCount        uint32 `json:"failureCount"`
	RefreshFailureCount uint32 `json:"refreshFailureCount"`
	SuccessCount        uint64 `json:"successCount"`
	IsCurrent           bool   `json:"isCurrent"`
	ExpiresAt           string `json:"expiresAt,omitempty"`
	AuthMethod          string `json:"authMethod,omitempty"`
	HasProfileARN       bool   `json:"hasProfileArn"`
	RefreshTokenHash    string `json:"refreshTokenHash,omitempty"`
	APIKeyHash          string `json:"apiKeyHash,omitempty"`
	MaskedAPIKey        string `json:"maskedApiKey,omitempty"`
	Email               string `json:"email,omitempty"`
	LastUsedAt          string `json:"lastUsedAt,omitempty"`
	HasProxy            bool   `json:"hasProxy"`
	ProxyURL            string `json:"proxyUrl,omitempty"`
	DisabledReason      string `json:"disabledReason,omitempty"`
	Endpoint            string `json:"endpoint"`
	SubscriptionTitle   string `json:"subscriptionTitle,omitempty"`
	Region              string `json:"region,omitempty"`
	Suspended           bool   `json:"suspended"`
	QuotaExhausted      bool   `json:"quotaExhausted"`
	RateLimitedUntil    string `json:"rateLimitedUntil,omitempty"`
	LastFailure         string `json:"lastFailure,omitempty"`
	SuspendedCheckedAt  string `json:"suspendedCheckedAt,omitempty"`
	SuspendedCheckDueAt string `json:"suspendedCheckDueAt,omitempty"`
}

type adminListResponse struct {
	Total             int                          `json:"total"`
	Available         int                          `json:"available"`
	CurrentID         int64                        `json:"currentId"`
	LoadBalancingMode string                       `json:"loadBalancingMode"`
	SuspendedRecovery adminSuspendedRecoveryStatus `json:"suspendedRecovery"`
	Page              int                          `json:"page"`
	PageSize          int                          `json:"pageSize"`
	HasMore           bool                         `json:"hasMore"`
	Credentials       []adminCredentialItem        `json:"credentials"`
}

type adminSuspendedRecoveryStatus struct {
	Running        bool   `json:"running"`
	LastStartedAt  string `json:"lastStartedAt,omitempty"`
	LastFinishedAt string `json:"lastFinishedAt,omitempty"`
	Checked        int    `json:"checked"`
	Recovered      int    `json:"recovered"`
	StillSuspended int    `json:"stillSuspended"`
	QuotaExhausted int    `json:"quotaExhausted"`
	Failed         int    `json:"failed"`
}

type adminAddRequest struct {
	RefreshToken  string `json:"refreshToken"`
	AuthMethod    string `json:"authMethod"`
	ClientID      string `json:"clientId"`
	ClientSecret  string `json:"clientSecret"`
	Priority      int    `json:"priority"`
	Region        string `json:"region"`
	AuthRegion    string `json:"authRegion"`
	APIRegion     string `json:"apiRegion"`
	MachineID     string `json:"machineId"`
	Email         string `json:"email"`
	ProxyURL      string `json:"proxyUrl"`
	ProxyUsername string `json:"proxyUsername"`
	ProxyPassword string `json:"proxyPassword"`
	KiroAPIKey    string `json:"kiroApiKey"`
	Endpoint      string `json:"endpoint"`
	ProfileARN    string `json:"profileArn"`
}

type adminAddResponse struct {
	Success      bool   `json:"success"`
	Message      string `json:"message"`
	CredentialID int64  `json:"credentialId"`
}

type adminSetDisabledRequest struct {
	Disabled bool   `json:"disabled"`
	Reason   string `json:"reason,omitempty"`
}

type adminSetPriorityRequest struct {
	Priority int `json:"priority"`
}

type adminSetLoadBalancingRequest struct {
	Mode string `json:"mode"`
}

type adminBulkRequest struct {
	Action string  `json:"action"`
	IDs    []int64 `json:"ids"`
}

type adminBulkItemResult struct {
	ID      int64  `json:"id"`
	Success bool   `json:"success"`
	Message string `json:"message,omitempty"`
}

type adminBulkResponse struct {
	Success   bool                  `json:"success"`
	Action    string                `json:"action"`
	Requested int                   `json:"requested"`
	Completed int                   `json:"completed"`
	Failed    int                   `json:"failed"`
	Results   []adminBulkItemResult `json:"results"`
}

type adminProbeRequest struct {
	IDs           []int64 `json:"ids"`
	ForceRefresh  bool    `json:"forceRefresh"`
	Concurrency   int     `json:"concurrency"`
	TimeoutSecond int     `json:"timeoutSecond"`
	IncludeManual bool    `json:"includeManual"`
}

func NewState(apiKey string, tm *credential.TokenManager, p *provider.Provider) *AdminState {
	return &AdminState{apiKey: apiKey, tokenManager: tm, provider: p}
}

func sha256Short(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:16]
}

func maskAPIKey(k string) string {
	k = strings.TrimSpace(k)
	if len(k) > 12 {
		return k[:4] + "..." + k[len(k)-4:]
	}
	return "***"
}

func writeAdminError(w http.ResponseWriter, status int, errorType, message string) {
	respond.JSON(w, status, map[string]any{
		"error": map[string]any{
			"type":    errorType,
			"message": message,
		},
	})
}

func adminAuth(apiKey string, next http.Handler) http.Handler {
	expected := []byte(apiKey)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := strings.TrimSpace(r.Header.Get("x-api-key"))
		if got == "" {
			authz := strings.TrimSpace(r.Header.Get("Authorization"))
			if strings.HasPrefix(strings.ToLower(authz), "bearer ") {
				got = strings.TrimSpace(authz[7:])
			}
		}
		if len(got) == 0 || subtle.ConstantTimeCompare([]byte(got), expected) != 1 {
			writeAdminError(w, http.StatusUnauthorized, "authentication_error", "Invalid or missing admin API key")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func BuildRoutes(mux *http.ServeMux, state *AdminState) {
	wrap := func(h http.Handler) http.Handler { return adminAuth(state.apiKey, h) }

	mux.Handle("/api/admin/credentials", wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			adminListCredentials(w, r, state)
		case http.MethodPost:
			adminAddCredential(w, r, state)
		default:
			writeAdminError(w, http.StatusMethodNotAllowed, "invalid_request", "method not allowed")
		}
	})))

	// 精确路径优先于 "/api/admin/credentials/" 子树匹配
	mux.Handle("/api/admin/credentials/import", wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeAdminError(w, http.StatusMethodNotAllowed, "invalid_request", "method not allowed")
			return
		}
		adminImportCredentials(w, r, state)
	})))

	mux.Handle("/api/admin/credentials/bulk", wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeAdminError(w, http.StatusMethodNotAllowed, "invalid_request", "method not allowed")
			return
		}
		adminBulkOperate(w, r, state)
	})))

	mux.Handle("/api/admin/credentials/purge-invalid", wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeAdminError(w, http.StatusMethodNotAllowed, "invalid_request", "method not allowed")
			return
		}
		removed := state.tokenManager.PurgeInvalid()
		respond.JSON(w, http.StatusOK, map[string]any{
			"success": true,
			"removed": len(removed),
			"ids":     removed,
		})
	})))

	mux.Handle("/api/admin/credentials/purge-suspended", wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeAdminError(w, http.StatusMethodNotAllowed, "invalid_request", "method not allowed")
			return
		}
		removed := state.tokenManager.PurgeSuspended()
		respond.JSON(w, http.StatusOK, map[string]any{
			"success": true,
			"removed": len(removed),
			"ids":     removed,
		})
	})))

	mux.Handle("/api/admin/credentials/recover-suspended", wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeAdminError(w, http.StatusMethodNotAllowed, "invalid_request", "method not allowed")
			return
		}
		result := state.provider.RecoverSuspendedCredentials(r.Context())
		respond.JSON(w, http.StatusOK, result)
	})))

	mux.Handle("/api/admin/credentials/probe", wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeAdminError(w, http.StatusMethodNotAllowed, "invalid_request", "method not allowed")
			return
		}
		adminProbeCredentials(w, r, state)
	})))

	mux.Handle("/api/admin/credentials/", wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		adminCredentialSubroute(w, r, state)
	})))

	mux.Handle("/api/admin/config/load-balancing", wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			respond.JSON(w, http.StatusOK, map[string]any{"mode": state.tokenManager.LoadBalancingMode()})
		case http.MethodPut:
			var req adminSetLoadBalancingRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				writeAdminError(w, http.StatusBadRequest, "invalid_request", "请求体不是合法 JSON")
				return
			}
			mode := strings.ToLower(strings.TrimSpace(req.Mode))
			if mode != "priority" && mode != "balanced" {
				writeAdminError(w, http.StatusBadRequest, "invalid_request", "mode 必须是 priority 或 balanced")
				return
			}
			state.tokenManager.SetLoadBalancingMode(mode)
			respond.JSON(w, http.StatusOK, adminSuccess{Success: true, Message: "已更新负载均衡模式"})
		default:
			writeAdminError(w, http.StatusMethodNotAllowed, "invalid_request", "method not allowed")
		}
	})))
}

func adminCredentialSubroute(w http.ResponseWriter, r *http.Request, state *AdminState) {
	path := strings.TrimPrefix(r.URL.Path, "/api/admin/credentials/")
	parts := strings.Split(path, "/")
	if len(parts) == 0 || parts[0] == "" {
		writeAdminError(w, http.StatusNotFound, "not_found", "not found")
		return
	}
	id, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", "非法凭据 ID")
		return
	}

	if len(parts) == 1 {
		if r.Method == http.MethodDelete {
			if err := state.tokenManager.RemoveCredential(id); err != nil {
				writeAdminError(w, http.StatusNotFound, "not_found", err.Error())
				return
			}
			respond.JSON(w, http.StatusOK, adminSuccess{Success: true, Message: "凭据已删除"})
			return
		}
		writeAdminError(w, http.StatusMethodNotAllowed, "invalid_request", "method not allowed")
		return
	}

	switch parts[1] {
	case "disabled":
		if r.Method != http.MethodPost {
			writeAdminError(w, http.StatusMethodNotAllowed, "invalid_request", "method not allowed")
			return
		}
		var req adminSetDisabledRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_request", "请求体不是合法 JSON")
			return
		}
		reason := req.Reason
		if req.Disabled && reason == "" {
			reason = "manual"
		}
		if err := state.tokenManager.SetDisabled(id, req.Disabled, reason); err != nil {
			writeAdminError(w, http.StatusNotFound, "not_found", err.Error())
			return
		}
		respond.JSON(w, http.StatusOK, adminSuccess{Success: true, Message: "已更新禁用状态"})
	case "priority":
		if r.Method != http.MethodPost {
			writeAdminError(w, http.StatusMethodNotAllowed, "invalid_request", "method not allowed")
			return
		}
		var req adminSetPriorityRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_request", "请求体不是合法 JSON")
			return
		}
		if err := state.tokenManager.SetPriority(id, req.Priority); err != nil {
			writeAdminError(w, http.StatusNotFound, "not_found", err.Error())
			return
		}
		respond.JSON(w, http.StatusOK, adminSuccess{Success: true, Message: "已更新优先级"})
	case "reset":
		if r.Method != http.MethodPost {
			writeAdminError(w, http.StatusMethodNotAllowed, "invalid_request", "method not allowed")
			return
		}
		if err := state.tokenManager.ResetFailure(id); err != nil {
			writeAdminError(w, http.StatusNotFound, "not_found", err.Error())
			return
		}
		respond.JSON(w, http.StatusOK, adminSuccess{Success: true, Message: "已重置失败计数"})
	case "refresh":
		if r.Method != http.MethodPost {
			writeAdminError(w, http.StatusMethodNotAllowed, "invalid_request", "method not allowed")
			return
		}
		if _, err := state.tokenManager.ForceRefreshByID(r.Context(), id); err != nil {
			writeAdminError(w, http.StatusBadGateway, "api_error", err.Error())
			return
		}
		respond.JSON(w, http.StatusOK, adminSuccess{Success: true, Message: "刷新成功"})
	case "balance":
		if r.Method != http.MethodGet {
			writeAdminError(w, http.StatusMethodNotAllowed, "invalid_request", "method not allowed")
			return
		}
		usage, err := state.provider.FetchUsageLimits(r.Context(), id)
		if err != nil {
			writeAdminError(w, http.StatusBadGateway, "api_error", err.Error())
			return
		}
		respond.JSON(w, http.StatusOK, map[string]any{
			"id":                id,
			"subscriptionTitle": usage.SubscriptionTitle,
			"currentUsage":      usage.CurrentUsage,
			"usageLimit":        usage.UsageLimit,
			"remaining":         usage.Remaining,
			"usagePercentage":   usage.UsagePercentage,
			"nextResetAt":       usage.NextResetAt,
		})
	default:
		writeAdminError(w, http.StatusNotFound, "not_found", "unknown action")
	}
}

func adminListCredentials(w http.ResponseWriter, r *http.Request, state *AdminState) {
	creds, states, currentID, mode := state.tokenManager.ListSnapshot()
	cfg := state.tokenManager.ConfigSnapshot()

	// 解析分页参数：page 从 1 开始；page=0 或未传视为返回全部（兼容旧客户端）
	q := r.URL.Query()
	page, _ := strconv.Atoi(strings.TrimSpace(q.Get("page")))
	pageSize, _ := strconv.Atoi(strings.TrimSpace(q.Get("pageSize")))
	const (
		defaultPageSize = 20
		maxPageSize     = 200
	)
	paginated := page > 0
	if paginated {
		if pageSize <= 0 {
			pageSize = defaultPageSize
		}
		if pageSize > maxPageSize {
			pageSize = maxPageSize
		}
	}

	// 先按全量数据统计 available
	available := 0
	for i, cred := range creds {
		st := states[i]
		if !cred.Disabled && !st.Suspended && !st.QuotaExhausted {
			available++
		}
	}

	// 截取当前页索引范围
	total := len(creds)
	start, end := 0, total
	if paginated {
		start = (page - 1) * pageSize
		if start > total {
			start = total
		}
		end = start + pageSize
		if end > total {
			end = total
		}
	}

	items := make([]adminCredentialItem, 0, end-start)
	now := time.Now()
	for i := start; i < end; i++ {
		cred := creds[i]
		st := states[i]

		item := adminCredentialItem{
			ID:                  cred.ID,
			Priority:            cred.Priority,
			Disabled:            cred.Disabled,
			FailureCount:        st.FailureCount,
			RefreshFailureCount: st.RefreshFailureCount,
			SuccessCount:        st.SuccessCount,
			IsCurrent:           cred.ID == currentID,
			ExpiresAt:           cred.ExpiresAt,
			AuthMethod:          cred.AuthMethod,
			HasProfileARN:       strings.TrimSpace(cred.ProfileARN) != "",
			Email:               cred.Email,
			HasProxy:            strings.TrimSpace(cred.ProxyURL) != "",
			ProxyURL:            cred.ProxyURL,
			DisabledReason:      st.DisabledReason,
			SubscriptionTitle:   cred.SubscriptionTitle,
			Region:              cred.EffectiveAPIRegion(cfg),
			Suspended:           st.Suspended,
			QuotaExhausted:      st.QuotaExhausted,
			LastFailure:         st.LastFailure,
		}
		if cred.IsAPIKeyCredential() {
			item.APIKeyHash = sha256Short(cred.KiroAPIKey)
			item.MaskedAPIKey = maskAPIKey(cred.KiroAPIKey)
		} else if strings.TrimSpace(cred.RefreshToken) != "" {
			item.RefreshTokenHash = sha256Short(cred.RefreshToken)
		}
		if !st.LastUsedAt.IsZero() {
			item.LastUsedAt = st.LastUsedAt.UTC().Format(time.RFC3339)
		}
		if !st.SuspendedCheckedAt.IsZero() {
			item.SuspendedCheckedAt = st.SuspendedCheckedAt.UTC().Format(time.RFC3339)
		}
		if !st.SuspendedCheckDueAt.IsZero() {
			item.SuspendedCheckDueAt = st.SuspendedCheckDueAt.UTC().Format(time.RFC3339)
		}
		if !st.RateLimitedUntil.IsZero() && st.RateLimitedUntil.After(now) {
			item.RateLimitedUntil = st.RateLimitedUntil.UTC().Format(time.RFC3339)
		}
		endpoint := strings.TrimSpace(cred.Endpoint)
		if endpoint == "" {
			endpoint = cfg.DefaultEndpoint
		}
		item.Endpoint = endpoint
		items = append(items, item)
	}

	resp := adminListResponse{
		Total:             total,
		Available:         available,
		CurrentID:         currentID,
		LoadBalancingMode: mode,
		Credentials:       items,
	}
	if state.provider != nil {
		st := state.provider.SuspendedRecoveryStatus()
		resp.SuspendedRecovery = adminSuspendedRecoveryStatus{
			Running:        st.Running,
			Checked:        st.Checked,
			Recovered:      st.Recovered,
			StillSuspended: st.StillSuspended,
			QuotaExhausted: st.QuotaExhausted,
			Failed:         st.Failed,
		}
		if !st.LastStartedAt.IsZero() {
			resp.SuspendedRecovery.LastStartedAt = st.LastStartedAt.UTC().Format(time.RFC3339)
		}
		if !st.LastFinishedAt.IsZero() {
			resp.SuspendedRecovery.LastFinishedAt = st.LastFinishedAt.UTC().Format(time.RFC3339)
		}
	}
	if paginated {
		resp.Page = page
		resp.PageSize = pageSize
		resp.HasMore = end < total
	}
	respond.JSON(w, http.StatusOK, resp)
}

func adminAddCredential(w http.ResponseWriter, r *http.Request, state *AdminState) {
	var req adminAddRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", "请求体不是合法 JSON")
		return
	}

	authMethod := credential.CanonicalAuthMethod(req.AuthMethod)
	if authMethod == "" {
		if strings.TrimSpace(req.KiroAPIKey) != "" {
			authMethod = "api_key"
		} else if strings.TrimSpace(req.ClientID) != "" && strings.TrimSpace(req.ClientSecret) != "" {
			authMethod = "idc"
		} else {
			authMethod = "social"
		}
	}

	if authMethod == "api_key" {
		if strings.TrimSpace(req.KiroAPIKey) == "" {
			writeAdminError(w, http.StatusBadRequest, "invalid_request", "api_key 凭据必须提供 kiroApiKey")
			return
		}
	} else {
		if strings.TrimSpace(req.RefreshToken) == "" {
			writeAdminError(w, http.StatusBadRequest, "invalid_request", "OAuth 凭据必须提供 refreshToken")
			return
		}
		if authMethod == "idc" && (strings.TrimSpace(req.ClientID) == "" || strings.TrimSpace(req.ClientSecret) == "") {
			writeAdminError(w, http.StatusBadRequest, "invalid_request", "idc 凭据必须提供 clientId 和 clientSecret")
			return
		}
	}

	cred := credential.Credential{
		RefreshToken:  strings.TrimSpace(req.RefreshToken),
		AuthMethod:    authMethod,
		ClientID:      strings.TrimSpace(req.ClientID),
		ClientSecret:  strings.TrimSpace(req.ClientSecret),
		Priority:      req.Priority,
		Region:        strings.TrimSpace(req.Region),
		AuthRegion:    strings.TrimSpace(req.AuthRegion),
		APIRegion:     strings.TrimSpace(req.APIRegion),
		MachineID:     strings.TrimSpace(req.MachineID),
		Email:         strings.TrimSpace(req.Email),
		ProxyURL:      strings.TrimSpace(req.ProxyURL),
		ProxyUsername: strings.TrimSpace(req.ProxyUsername),
		ProxyPassword: strings.TrimSpace(req.ProxyPassword),
		KiroAPIKey:    strings.TrimSpace(req.KiroAPIKey),
		Endpoint:      strings.TrimSpace(req.Endpoint),
		ProfileARN:    strings.TrimSpace(req.ProfileARN),
	}

	id, err := state.tokenManager.AddCredential(cred)
	if err != nil {
		writeAdminError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}

	respond.JSON(w, http.StatusOK, adminAddResponse{
		Success:      true,
		Message:      fmt.Sprintf("已添加凭据 #%d", id),
		CredentialID: id,
	})
}

func adminBulkOperate(w http.ResponseWriter, r *http.Request, state *AdminState) {
	var req adminBulkRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", "请求体不是合法 JSON")
		return
	}

	action := strings.ToLower(strings.TrimSpace(req.Action))
	switch action {
	case "refresh", "reset", "disable", "enable", "delete":
	default:
		writeAdminError(w, http.StatusBadRequest, "invalid_request", "action 必须是 refresh/reset/disable/enable/delete")
		return
	}

	ids := uniquePositiveIDs(req.IDs)
	if len(ids) == 0 {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", "ids 不能为空")
		return
	}
	if len(ids) > 500 {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", "单次批量操作最多 500 个凭据")
		return
	}

	resp := adminBulkResponse{
		Success:   true,
		Action:    action,
		Requested: len(ids),
		Results:   make([]adminBulkItemResult, 0, len(ids)),
	}

	for _, id := range ids {
		item := adminBulkItemResult{ID: id}
		var err error

		switch action {
		case "refresh":
			_, err = state.tokenManager.ForceRefreshByID(r.Context(), id)
		case "reset":
			err = state.tokenManager.ResetFailure(id)
		case "disable":
			err = state.tokenManager.SetDisabled(id, true, "manual")
		case "enable":
			err = state.tokenManager.SetDisabled(id, false, "")
		case "delete":
			err = state.tokenManager.RemoveCredential(id)
		}

		if err != nil {
			item.Message = err.Error()
			resp.Failed++
		} else {
			item.Success = true
			resp.Completed++
		}
		resp.Results = append(resp.Results, item)
	}

	respond.JSON(w, http.StatusOK, resp)
}

func adminProbeCredentials(w http.ResponseWriter, r *http.Request, state *AdminState) {
	if state.provider == nil {
		writeAdminError(w, http.StatusServiceUnavailable, "service_unavailable", "provider 未初始化")
		return
	}

	var req adminProbeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && err != io.EOF {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", "请求体不是合法 JSON")
		return
	}

	ids := uniquePositiveIDs(req.IDs)
	if len(ids) > 500 {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", "单次探测最多 500 个凭据")
		return
	}

	timeout := time.Duration(req.TimeoutSecond) * time.Second
	if req.TimeoutSecond <= 0 {
		timeout = 20 * time.Second
	}
	result := state.provider.ProbeCredentials(r.Context(), provider.CredentialProbeOptions{
		IDs:           ids,
		ForceRefresh:  req.ForceRefresh,
		Concurrency:   req.Concurrency,
		Timeout:       timeout,
		IncludeManual: req.IncludeManual,
	})
	respond.JSON(w, http.StatusOK, result)
}

// adminImportCredentials 接收 multipart/form-data 上传的一个或多个 .json 凭据文件。
// 每个文件可以是单对象或数组；ProfileARN、ExpiresAt 字段在导入时被丢弃，由首次 refresh 填充。
// 已存在（refreshToken/kiroApiKey hash 相同）的凭据会被 skip。
func adminImportCredentials(w http.ResponseWriter, r *http.Request, state *AdminState) {
	const maxMem = 32 << 20 // 32MB 内存缓冲
	if err := r.ParseMultipartForm(maxMem); err != nil {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", "解析 multipart 失败: "+err.Error())
		return
	}
	form := r.MultipartForm
	if form == nil || len(form.File) == 0 {
		writeAdminError(w, http.StatusBadRequest, "invalid_request", "缺少文件字段")
		return
	}

	existing, _, _, _ := state.tokenManager.ListSnapshot()
	hashIndex := map[string]int64{}
	for _, c := range existing {
		for _, h := range credentialHashes(c) {
			hashIndex[h] = c.ID
		}
	}

	type fileError struct {
		Name string `json:"name"`
		Err  string `json:"err"`
	}
	imported := make([]int64, 0)
	skipped := 0
	errs := make([]fileError, 0)

	for _, fhs := range form.File {
		for _, fh := range fhs {
			name := fh.Filename
			f, err := fh.Open()
			if err != nil {
				errs = append(errs, fileError{Name: name, Err: err.Error()})
				continue
			}
			data, err := io.ReadAll(f)
			f.Close()
			if err != nil {
				errs = append(errs, fileError{Name: name, Err: err.Error()})
				continue
			}
			parsed, perr := parseUploadedCredentials(data)
			if perr != nil {
				errs = append(errs, fileError{Name: name, Err: perr.Error()})
				continue
			}
			if len(parsed) == 0 {
				errs = append(errs, fileError{Name: name, Err: "文件未包含凭据"})
				continue
			}
			for _, cred := range parsed {
				// 导入时丢弃不可信字段
				cred.ProfileARN = ""
				cred.ExpiresAt = ""
				cred.AccessToken = ""
				cred.ID = 0
				cred.AuthMethod = credential.CanonicalAuthMethod(cred.AuthMethod)
				if cred.AuthMethod == "" {
					switch {
					case strings.TrimSpace(cred.KiroAPIKey) != "":
						cred.AuthMethod = "api_key"
					case strings.TrimSpace(cred.ClientID) != "" && strings.TrimSpace(cred.ClientSecret) != "":
						cred.AuthMethod = "idc"
					default:
						cred.AuthMethod = "social"
					}
				}

				// 去重
				dup := false
				for _, h := range credentialHashes(cred) {
					if id, ok := hashIndex[h]; ok {
						skipped++
						_ = id
						dup = true
						break
					}
				}
				if dup {
					continue
				}
				newID, err := state.tokenManager.AddCredential(cred)
				if err != nil {
					errs = append(errs, fileError{Name: name, Err: err.Error()})
					continue
				}
				imported = append(imported, newID)
				for _, h := range credentialHashes(cred) {
					hashIndex[h] = newID
				}
			}
		}
	}

	respond.JSON(w, http.StatusOK, map[string]any{
		"success":  true,
		"imported": len(imported),
		"skipped":  skipped,
		"errors":   errs,
		"ids":      imported,
	})
}

// parseUploadedCredentials 先尝试数组再单对象解析
func parseUploadedCredentials(data []byte) ([]credential.Credential, error) {
	if len(bytesTrimSpace(data)) == 0 {
		return nil, fmt.Errorf("空文件")
	}
	var list []credential.Credential
	if err := json.Unmarshal(data, &list); err == nil {
		return list, nil
	}
	var single credential.Credential
	if err := json.Unmarshal(data, &single); err != nil {
		return nil, err
	}
	return []credential.Credential{single}, nil
}

func bytesTrimSpace(b []byte) []byte {
	return []byte(strings.TrimSpace(string(b)))
}

func uniquePositiveIDs(ids []int64) []int64 {
	out := make([]int64, 0, len(ids))
	seen := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// credentialHashes 返回用于去重的 hash 列表（refreshToken / kiroApiKey）
func credentialHashes(c credential.Credential) []string {
	out := make([]string, 0, 2)
	if rt := strings.TrimSpace(c.RefreshToken); rt != "" {
		out = append(out, "rt:"+sha256Short(rt))
	}
	if key := strings.TrimSpace(c.KiroAPIKey); key != "" {
		out = append(out, "key:"+sha256Short(key))
	}
	return out
}
