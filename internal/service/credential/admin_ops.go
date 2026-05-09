package credential

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// 以下为 Admin API 使用的凭据管理方法

func (tm *TokenManager) findIndexByID(id int64) int {
	for i, c := range tm.creds {
		if c.ID == id {
			return i
		}
	}
	return -1
}

// IndexByID 返回指定 ID 的凭据索引；不存在返回 -1。
func (tm *TokenManager) IndexByID(id int64) int {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	return tm.findIndexByID(id)
}

// ListSnapshot 返回所有凭据和对应运行时状态的快照（按当前顺序）
func (tm *TokenManager) ListSnapshot() ([]Credential, []credentialRuntimeState, int64, string) {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	creds := make([]Credential, len(tm.creds))
	copy(creds, tm.creds)
	states := make([]credentialRuntimeState, len(tm.states))
	copy(states, tm.states)
	return creds, states, tm.currentID, tm.loadBalancing
}

// AddCredential 添加凭据，自动分配 ID 并按优先级重新排序
func (tm *TokenManager) AddCredential(cred Credential) (int64, error) {
	tm.mu.Lock()
	cred.AuthMethod = canonicalAuthMethod(cred.AuthMethod)
	if cred.ID == 0 {
		cred.ID = tm.nextID
		tm.nextID++
	} else if cred.ID >= tm.nextID {
		tm.nextID = cred.ID + 1
	}
	tm.creds = append(tm.creds, cred)
	tm.states = append(tm.states, credentialRuntimeState{DisabledReason: strings.TrimSpace(cred.DisabledReason)})

	tm.sortCredentialsLocked()
	if idx := tm.findIndexByID(cred.ID); idx >= 0 {
		tm.scheduleKeepAliveLocked(idx, time.Now())
	}
	tm.mu.Unlock()
	tm.persistCredentials()
	return cred.ID, nil
}

// RemoveCredential 按 ID 删除凭据
func (tm *TokenManager) RemoveCredential(id int64) error {
	tm.mu.Lock()
	idx := tm.findIndexByID(id)
	if idx < 0 {
		tm.mu.Unlock()
		return fmt.Errorf("凭据不存在: %d", id)
	}
	tm.creds = append(tm.creds[:idx], tm.creds[idx+1:]...)
	tm.states = append(tm.states[:idx], tm.states[idx+1:]...)
	tm.mu.Unlock()
	tm.persistCredentials()
	return nil
}

func (tm *TokenManager) purgeWhere(match func(Credential, credentialRuntimeState) bool) []int64 {
	tm.mu.Lock()
	removed := make([]int64, 0)
	kept := make([]Credential, 0, len(tm.creds))
	keptStates := make([]credentialRuntimeState, 0, len(tm.states))
	for i, c := range tm.creds {
		st := tm.states[i]
		if match(c, st) {
			removed = append(removed, c.ID)
			continue
		}
		kept = append(kept, c)
		keptStates = append(keptStates, st)
	}
	tm.creds = kept
	tm.states = keptStates
	tm.mu.Unlock()

	if len(removed) > 0 {
		tm.persistCredentials()
	}
	return removed
}

// PurgeInvalid 清理"明确失效"的凭据，返回被删除的 ID 列表。
// 判定条件：disabled == true 且 disabledReason ∈ {too_many_failures, invalid_grant}。
// 明确排除：
//   - suspended（账号被上游临时挂起，有可能恢复）
//   - quotaExhausted（月度配额，下次重置后恢复）
//   - rateLimited（短时限流）
//   - manual disabled（用户主动禁用）
func (tm *TokenManager) PurgeInvalid() []int64 {
	return tm.purgeWhere(func(c Credential, st credentialRuntimeState) bool {
		reason := st.DisabledReason
		if strings.TrimSpace(reason) == "" {
			reason = c.DisabledReason
		}
		return c.Disabled && isInvalidDisabledReason(reason)
	})
}

func isInvalidDisabledReason(reason string) bool {
	switch strings.TrimSpace(reason) {
	case disabledReasonTooManyFailures, "invalid_grant":
		return true
	default:
		return false
	}
}

// PurgeSuspended 清理当前被上游标记为 suspended 的凭据，返回被删除的 ID 列表。
// 这是一个显式管理操作，用于批量剔除已经被平台挂起的账号。
func (tm *TokenManager) PurgeSuspended() []int64 {
	return tm.purgeWhere(func(_ Credential, st credentialRuntimeState) bool {
		return st.Suspended
	})
}

// SetDisabled 启用/禁用凭据
func (tm *TokenManager) SetDisabled(id int64, disabled bool, reason string) error {
	tm.mu.Lock()
	idx := tm.findIndexByID(id)
	if idx < 0 {
		tm.mu.Unlock()
		return fmt.Errorf("凭据不存在: %d", id)
	}
	tm.creds[idx].Disabled = disabled
	if disabled {
		tm.creds[idx].DisabledReason = reason
		tm.states[idx].DisabledReason = reason
		tm.states[idx].KeepAliveDueAt = time.Time{}
		tm.clearSuspendedRecoveryLocked(idx)
	} else {
		tm.creds[idx].DisabledReason = ""
		tm.states[idx].DisabledReason = ""
		tm.states[idx].FailureCount = 0
		tm.states[idx].Suspended = false
		tm.states[idx].QuotaExhausted = false
		tm.states[idx].RateLimitedUntil = time.Time{}
		tm.clearSuspendedRecoveryLocked(idx)
		tm.scheduleKeepAliveLocked(idx, time.Now())
	}
	tm.mu.Unlock()
	tm.persistCredentials()
	return nil
}

// SetPriority 修改优先级，触发重新排序
func (tm *TokenManager) SetPriority(id int64, priority int) error {
	tm.mu.Lock()
	idx := tm.findIndexByID(id)
	if idx < 0 {
		tm.mu.Unlock()
		return fmt.Errorf("凭据不存在: %d", id)
	}
	tm.creds[idx].Priority = priority
	tm.sortCredentialsLocked()
	tm.mu.Unlock()
	tm.persistCredentials()
	return nil
}

// ResetFailure 重置失败计数和运行时状态
func (tm *TokenManager) ResetFailure(id int64) error {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	idx := tm.findIndexByID(id)
	if idx < 0 {
		return fmt.Errorf("凭据不存在: %d", id)
	}
	tm.states[idx].FailureCount = 0
	tm.states[idx].RefreshFailureCount = 0
	tm.states[idx].Suspended = false
	tm.states[idx].QuotaExhausted = false
	tm.states[idx].RateLimitedUntil = time.Time{}
	tm.states[idx].LastFailure = ""
	tm.clearSuspendedRecoveryLocked(idx)
	tm.scheduleKeepAliveLocked(idx, time.Now())
	return nil
}

// ForceRefreshByID 按凭据 ID 强制刷新 token
func (tm *TokenManager) ForceRefreshByID(ctx context.Context, id int64) (Credential, error) {
	lk := tm.refreshLockFor(id)
	lk.Lock()
	defer lk.Unlock()

	tm.mu.Lock()
	idx := tm.findIndexByID(id)
	if idx < 0 {
		tm.mu.Unlock()
		return Credential{}, fmt.Errorf("凭据不存在: %d", id)
	}
	cred := tm.creds[idx]
	tm.mu.Unlock()

	logger.Debug("按 ID 强制刷新凭据", "credential_id", cred.ID, "auth", effectiveAuthMethod(cred), "priority", cred.Priority)

	if cred.IsAPIKeyCredential() {
		if strings.TrimSpace(cred.KiroAPIKey) == "" {
			return Credential{}, fmt.Errorf("API Key 凭据缺少 kiroApiKey")
		}
		return cred, nil
	}

	refreshed, err := refreshCredential(ctx, tm.config, cred)
	if err != nil {
		var permanent *PermanentRefreshError
		if errors.As(err, &permanent) {
			tm.mu.Lock()
			if idx = tm.findIndexByID(id); idx >= 0 {
				tm.creds[idx].Disabled = true
				tm.creds[idx].DisabledReason = "invalid_grant"
				tm.states[idx].DisabledReason = "invalid_grant"
				tm.states[idx].KeepAliveDueAt = time.Time{}
			}
			tm.mu.Unlock()
			tm.persistCredentials()
			return Credential{}, err
		}

		var count uint32
		tm.mu.Lock()
		if idx = tm.findIndexByID(id); idx >= 0 {
			tm.states[idx].RefreshFailureCount++
			count = tm.states[idx].RefreshFailureCount
			if count >= maxRefreshFailuresPerCredential {
				tm.creds[idx].Disabled = true
				tm.creds[idx].DisabledReason = disabledReasonTooManyFailures
				tm.states[idx].DisabledReason = disabledReasonTooManyFailures
				tm.states[idx].KeepAliveDueAt = time.Time{}
				logger.Warn("凭据连续刷新失败，自动禁用（可自愈）", "credential_id", id, "count", count)
			}
		}
		tm.mu.Unlock()
		if count >= maxRefreshFailuresPerCredential {
			tm.persistCredentials()
		}
		return Credential{}, err
	}

	tm.mu.Lock()
	idx = tm.findIndexByID(id)
	if idx < 0 {
		tm.mu.Unlock()
		return Credential{}, fmt.Errorf("凭据不存在: %d", id)
	}
	tm.creds[idx] = refreshed
	tm.states[idx].LastFailure = ""
	tm.states[idx].RefreshFailureCount = 0
	tm.scheduleKeepAliveLocked(idx, time.Now())
	cred = tm.creds[idx]
	tm.mu.Unlock()
	tm.persistCredentials()
	return cred, nil
}

// GetCredentialByID 读取凭据副本
func (tm *TokenManager) GetCredentialByID(id int64) (Credential, bool) {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	idx := tm.findIndexByID(id)
	if idx < 0 {
		return Credential{}, false
	}
	return tm.creds[idx], true
}

// SetLoadBalancingMode 切换负载均衡模式
func (tm *TokenManager) SetLoadBalancingMode(mode string) {
	tm.mu.Lock()
	tm.loadBalancing = mode
	tm.mu.Unlock()
}

// LoadBalancingMode 当前模式
func (tm *TokenManager) LoadBalancingMode() string {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	return tm.loadBalancing
}

func (tm *TokenManager) ConfigSnapshot() Config {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	return tm.config
}

func (tm *TokenManager) PersistCredentials() {
	tm.persistCredentials()
}
