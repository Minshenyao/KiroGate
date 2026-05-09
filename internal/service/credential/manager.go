package credential

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/anthropics/kiro-api-go/internal/config"
	"github.com/anthropics/kiro-api-go/internal/platform/httpclient"
	"github.com/anthropics/kiro-api-go/internal/platform/logging"
)

type Config = config.Config
type ProxySettings = httpclient.ProxySettings

var logger = logging.Logger

type Credential struct {
	ID                int64  `json:"id,omitempty"`
	AccessToken       string `json:"accessToken,omitempty"`
	RefreshToken      string `json:"refreshToken,omitempty"`
	ProfileARN        string `json:"profileArn,omitempty"`
	ExpiresAt         string `json:"expiresAt,omitempty"`
	AuthMethod        string `json:"authMethod,omitempty"`
	ClientID          string `json:"clientId,omitempty"`
	ClientSecret      string `json:"clientSecret,omitempty"`
	Priority          int    `json:"priority,omitempty"`
	Region            string `json:"region,omitempty"`
	AuthRegion        string `json:"authRegion,omitempty"`
	APIRegion         string `json:"apiRegion,omitempty"`
	MachineID         string `json:"machineId,omitempty"`
	Email             string `json:"email,omitempty"`
	SubscriptionTitle string `json:"subscriptionTitle,omitempty"`
	ProxyURL          string `json:"proxyUrl,omitempty"`
	ProxyUsername     string `json:"proxyUsername,omitempty"`
	ProxyPassword     string `json:"proxyPassword,omitempty"`
	Disabled          bool   `json:"disabled,omitempty"`
	DisabledReason    string `json:"disabledReason,omitempty"`
	KiroAPIKey        string `json:"kiroApiKey,omitempty"`
	Endpoint          string `json:"endpoint,omitempty"`
}

type TokenManager struct {
	config           Config
	creds            []Credential
	states           []credentialRuntimeState
	mu               sync.Mutex
	refreshLocks     map[int64]*sync.Mutex
	refreshLocksMu   sync.Mutex
	credentialsPath  string
	isMultipleFormat bool
	nextID           int64
	currentID        int64
	loadBalancing    string
	statsDirty       bool
	lastStatsSave    time.Time
}

const statsDebounceInterval = 60 * time.Second
const invalidCredentialCleanupInterval = 3 * time.Hour

type credentialRuntimeState struct {
	Suspended           bool
	QuotaExhausted      bool
	RateLimitedUntil    time.Time
	KeepAliveDueAt      time.Time
	SuspendedCheckDueAt time.Time
	SuspendedBackoff    time.Duration
	LastFailure         string
	FailureCount        uint32
	RefreshFailureCount uint32
	SuccessCount        uint64
	LastUsedAt          time.Time
	SuspendedCheckedAt  time.Time
	DisabledReason      string
}

type PermanentRefreshError struct {
	Message string
}

func (e *PermanentRefreshError) Error() string {
	return e.Message
}

// maxRefreshFailuresPerCredential 连续刷新失败超过此阈值自动禁用凭据
const maxRefreshFailuresPerCredential = 3
const suspendedRecoveryMaxBackoff = time.Hour

const (
	keepAliveTargetInterval  = 55 * time.Minute
	keepAliveLeadWindow      = 20 * time.Minute
	keepAliveRetryDelay      = 15 * time.Minute
	keepAliveBusyWindow      = 10 * time.Minute
	keepAliveNearExpiry      = 5 * time.Minute
	keepAliveMinPollDelay    = 30 * time.Second
	keepAliveMaxPollDelay    = 5 * time.Minute
	keepAliveImmediateJitter = 2 * time.Minute
)

// disabledReasonTooManyFailures 自动禁用原因常量
// Candidates() 返回空时凡带此原因的凭据会统一自愈
const disabledReasonTooManyFailures = "too_many_failures"

func LoadCredentials(path string) ([]Credential, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return []Credential{}, false, nil
		}
		return nil, false, err
	}

	if strings.TrimSpace(string(data)) == "" {
		return []Credential{}, false, nil
	}

	var list []Credential
	if err := json.Unmarshal(data, &list); err == nil {
		normalizeCredentials(list)
		return list, true, nil
	}

	var single Credential
	if err := json.Unmarshal(data, &single); err != nil {
		return nil, false, err
	}

	list = []Credential{single}
	normalizeCredentials(list)
	return list, false, nil
}

// LoadCredentialsDir 读取指定目录下所有 .json 文件（每文件一个凭据）。
// 以下字段被显式丢弃：profileArn 在首次 refresh 时由上游返回填充；expiresAt 置空会触发首次 refresh。
// 目录不存在或为空时返回空切片（首次启动、等待用户上传是合法状态）。
//
// 加载时会做一次"文件名规整"：
//   - 原始文件名若不是 "<id>-<slug>.json" 格式（比如 kiro-register 产出的 alice_at_xxx.json），
//     分配 ID 后会被重命名为标准格式；
//   - 期望文件名已存在则删除原文件（避免同凭据两份残留）；
//   - 目的是保证磁盘状态与内存状态一致，避免重启后计数翻倍。
func LoadCredentialsDir(dir string) ([]Credential, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			logger.Warn("凭据目录不存在，按空列表处理（若非首次启动请检查路径拼写）", "dir", dir)
			return []Credential{}, nil
		}
		return nil, err
	}

	type fileEntry struct {
		filename string
		cred     Credential
	}

	items := make([]fileEntry, 0, len(entries))
	var skippedDir, skippedUnderscore, skippedBadJSON, skippedEmpty int
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".json") {
			skippedDir++
			continue
		}
		if strings.HasPrefix(e.Name(), "_") {
			skippedUnderscore++
			continue
		}
		full := filepath.Join(dir, e.Name())
		data, rerr := os.ReadFile(full)
		if rerr != nil {
			logger.Warn("读取凭据文件失败", "path", full, "err", rerr)
			continue
		}
		if strings.TrimSpace(string(data)) == "" {
			skippedEmpty++
			continue
		}
		var cred Credential
		if err := json.Unmarshal(data, &cred); err != nil {
			logger.Warn("解析凭据文件失败", "path", full, "err", err)
			skippedBadJSON++
			continue
		}
		// 丢弃由 kiro-register 原始导出、实际不可信的字段
		cred.ProfileARN = ""
		cred.ExpiresAt = ""

		// 优先用 JSON 里写死的 ID；否则回退从文件名 "<num>-" 前缀解析
		if cred.ID == 0 {
			if id := idFromFilename(e.Name()); id > 0 {
				cred.ID = id
			}
		}
		items = append(items, fileEntry{filename: e.Name(), cred: cred})
	}

	// 分配 ID：已占用的先记下，剩下的找空位顺序分配
	usedID := map[int64]bool{}
	idCount := map[int64]int{}
	for _, it := range items {
		if it.cred.ID > 0 {
			idCount[it.cred.ID]++
		}
	}
	// 只把"唯一占用"的 ID 标为已用；出现多份的要重新分配
	for id, n := range idCount {
		if n == 1 {
			usedID[id] = true
		}
	}
	next := int64(1)
	for i := range items {
		if items[i].cred.ID == 0 || idCount[items[i].cred.ID] > 1 {
			for usedID[next] {
				next++
			}
			items[i].cred.ID = next
			usedID[next] = true
			next++
		}
	}

	// 规整磁盘：rename 或删重复
	var renamed, removed int
	for _, it := range items {
		want := credentialFileName(it.cred)
		if want == "" || want == it.filename {
			continue
		}
		oldPath := filepath.Join(dir, it.filename)
		newPath := filepath.Join(dir, want)
		if _, err := os.Stat(newPath); err == nil {
			// 目标已存在：原文件是重复项，删掉
			if err := os.Remove(oldPath); err != nil {
				logger.Warn("清理重复凭据文件失败", "path", oldPath, "err", err)
			} else {
				removed++
			}
			continue
		}
		if err := os.Rename(oldPath, newPath); err != nil {
			logger.Warn("重命名凭据文件失败", "from", it.filename, "to", want, "err", err)
		} else {
			renamed++
		}
	}

	list := make([]Credential, len(items))
	for i, it := range items {
		list[i] = it.cred
	}

	logger.Info("扫描凭据目录完成", "dir", dir,
		"entries", len(entries),
		"accepted", len(list),
		"non_json_or_dir", skippedDir,
		"underscore", skippedUnderscore,
		"empty", skippedEmpty,
		"bad_json", skippedBadJSON,
		"renamed", renamed,
		"removed_dup", removed,
	)

	normalizeCredentials(list)
	return list, nil
}

// idFromFilename 解析 "0012-xxx.json" 前缀为 int64；解析失败返回 0
func idFromFilename(name string) int64 {
	dash := strings.IndexByte(name, '-')
	if dash <= 0 {
		return 0
	}
	n, err := strconv.ParseInt(name[:dash], 10, 64)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

func normalizeCredentials(creds []Credential) {
	for i := range creds {
		creds[i].AuthMethod = canonicalAuthMethod(creds[i].AuthMethod)
		creds[i].DisabledReason = strings.TrimSpace(creds[i].DisabledReason)
		if creds[i].ID == 0 {
			creds[i].ID = int64(i + 1)
		}
	}
	sort.SliceStable(creds, func(i, j int) bool {
		if creds[i].Priority == creds[j].Priority {
			return creds[i].ID < creds[j].ID
		}
		return creds[i].Priority < creds[j].Priority
	})
}

func (tm *TokenManager) sortCredentialsLocked() {
	oldStates := make(map[int64]credentialRuntimeState, len(tm.states))
	for i, st := range tm.states {
		if i < len(tm.creds) {
			oldStates[tm.creds[i].ID] = st
		}
	}

	sort.SliceStable(tm.creds, func(i, j int) bool {
		if tm.creds[i].Priority == tm.creds[j].Priority {
			return tm.creds[i].ID < tm.creds[j].ID
		}
		return tm.creds[i].Priority < tm.creds[j].Priority
	})

	newStates := make([]credentialRuntimeState, len(tm.creds))
	for i, c := range tm.creds {
		if st, ok := oldStates[c.ID]; ok {
			newStates[i] = st
		}
		if strings.TrimSpace(newStates[i].DisabledReason) == "" {
			newStates[i].DisabledReason = strings.TrimSpace(c.DisabledReason)
		}
	}
	tm.states = newStates
}

func canonicalAuthMethod(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "builder-id", "iam":
		return "idc"
	case "apikey":
		return "api_key"
	default:
		return strings.ToLower(strings.TrimSpace(v))
	}
}

func CanonicalAuthMethod(v string) string {
	return canonicalAuthMethod(v)
}

func effectiveAuthMethod(c Credential) string {
	method := canonicalAuthMethod(c.AuthMethod)
	if method != "" {
		return method
	}
	if strings.TrimSpace(c.ClientID) != "" && strings.TrimSpace(c.ClientSecret) != "" {
		return "idc"
	}
	return "social"
}

func (c Credential) IsAPIKeyCredential() bool {
	return strings.TrimSpace(c.KiroAPIKey) != "" || canonicalAuthMethod(c.AuthMethod) == "api_key"
}

func (c Credential) EffectiveAuthRegion(cfg Config) string {
	if strings.TrimSpace(c.AuthRegion) != "" {
		return c.AuthRegion
	}
	if strings.TrimSpace(c.Region) != "" {
		return c.Region
	}
	return cfg.EffectiveAuthRegion()
}

func (c Credential) EffectiveAPIRegion(cfg Config) string {
	if strings.TrimSpace(c.APIRegion) != "" {
		return c.APIRegion
	}
	return cfg.EffectiveAPIRegion()
}

func (c Credential) EffectiveProxy(cfg Config) *ProxySettings {
	url := strings.TrimSpace(c.ProxyURL)
	if strings.EqualFold(url, "direct") {
		return nil
	}
	if url != "" {
		return &ProxySettings{
			URL:      url,
			Username: strings.TrimSpace(c.ProxyUsername),
			Password: strings.TrimSpace(c.ProxyPassword),
		}
	}
	if strings.TrimSpace(cfg.ProxyURL) == "" {
		return nil
	}
	return &ProxySettings{
		URL:      strings.TrimSpace(cfg.ProxyURL),
		Username: strings.TrimSpace(cfg.ProxyUsername),
		Password: strings.TrimSpace(cfg.ProxyPassword),
	}
}

func (c Credential) SupportsOpus() bool {
	if strings.TrimSpace(c.SubscriptionTitle) == "" {
		return true
	}
	return !strings.Contains(strings.ToUpper(c.SubscriptionTitle), "FREE")
}

func NewTokenManager(cfg Config, creds []Credential, credentialsPath string, isMultipleFormat bool) *TokenManager {
	states := make([]credentialRuntimeState, len(creds))
	var nextID int64 = 1
	for i, c := range creds {
		if c.ID >= nextID {
			nextID = c.ID + 1
		}
		states[i].DisabledReason = strings.TrimSpace(c.DisabledReason)
	}
	tm := &TokenManager{
		config:           cfg,
		creds:            creds,
		states:           states,
		refreshLocks:     make(map[int64]*sync.Mutex),
		credentialsPath:  credentialsPath,
		isMultipleFormat: isMultipleFormat,
		nextID:           nextID,
		loadBalancing:    cfg.LoadBalancingMode,
	}
	tm.loadStats()
	tm.mu.Lock()
	now := time.Now()
	for i := range tm.creds {
		tm.scheduleKeepAliveLocked(i, now)
	}
	tm.mu.Unlock()
	tm.startStatsFlusher()
	tm.startKeepAliveLoop()
	tm.startInvalidCredentialCleanupLoop()
	return tm
}

func (tm *TokenManager) hasCredentialPersistence() bool {
	return strings.TrimSpace(tm.config.CredentialsDir) != "" || strings.TrimSpace(tm.credentialsPath) != ""
}

func (tm *TokenManager) startInvalidCredentialCleanupLoop() {
	if !tm.hasCredentialPersistence() {
		return
	}
	go func() {
		ticker := time.NewTicker(invalidCredentialCleanupInterval)
		defer ticker.Stop()
		for range ticker.C {
			removed := tm.PurgeInvalid()
			if len(removed) == 0 {
				logger.Debug("自动清理失效凭据完成，无需删除")
				continue
			}
			logger.Info("自动清理失效凭据完成", "count", len(removed), "ids", removed)
		}
	}()
}

func keepAliveJitter(id int64, window time.Duration) time.Duration {
	if window <= 0 {
		return 0
	}
	seconds := int64(window / time.Second)
	if seconds <= 0 {
		return 0
	}
	// 用一个简单的乘法 hash 打散 ID，避免相邻 ID 扎堆在一起。
	slot := (id*1103515245 + 12345) % (seconds + 1)
	return time.Duration(slot) * time.Second
}

func parseExpiresAt(expiresAt string) (time.Time, bool) {
	if strings.TrimSpace(expiresAt) == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, expiresAt)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func keepAlivePollDelay(eligible int) time.Duration {
	if eligible <= 0 {
		return keepAliveMaxPollDelay
	}
	delay := keepAliveTargetInterval / time.Duration(eligible)
	if delay < keepAliveMinPollDelay {
		return keepAliveMinPollDelay
	}
	if delay > keepAliveMaxPollDelay {
		return keepAliveMaxPollDelay
	}
	return delay
}

func (tm *TokenManager) keepAliveEligibleLocked(index int) bool {
	if index < 0 || index >= len(tm.creds) {
		return false
	}
	cred := tm.creds[index]
	state := tm.states[index]
	if cred.Disabled || cred.IsAPIKeyCredential() {
		return false
	}
	if strings.TrimSpace(cred.RefreshToken) == "" {
		return false
	}
	if state.Suspended || state.QuotaExhausted {
		return false
	}
	if !state.RateLimitedUntil.IsZero() && state.RateLimitedUntil.After(time.Now()) {
		return false
	}
	return true
}

func (tm *TokenManager) keepAliveEligibleCountLocked() int {
	count := 0
	now := time.Now()
	for i := range tm.creds {
		cred := tm.creds[i]
		state := tm.states[i]
		if cred.Disabled || cred.IsAPIKeyCredential() {
			continue
		}
		if strings.TrimSpace(cred.RefreshToken) == "" {
			continue
		}
		if state.Suspended || state.QuotaExhausted {
			continue
		}
		if !state.RateLimitedUntil.IsZero() && state.RateLimitedUntil.After(now) {
			continue
		}
		count++
	}
	return count
}

func (tm *TokenManager) scheduleKeepAliveLocked(index int, now time.Time) {
	if !tm.keepAliveEligibleLocked(index) {
		tm.states[index].KeepAliveDueAt = time.Time{}
		return
	}
	if strings.TrimSpace(tm.creds[index].AccessToken) == "" {
		tm.states[index].KeepAliveDueAt = now.Add(5*time.Minute + keepAliveJitter(tm.creds[index].ID, 10*time.Minute))
		return
	}

	target := now.Add(keepAliveTargetInterval)
	if expiry, ok := parseExpiresAt(tm.creds[index].ExpiresAt); ok {
		deadline := expiry.Add(-keepAliveNearExpiry)
		if deadline.Before(target) {
			target = deadline
		}
	} else {
		tm.states[index].KeepAliveDueAt = now.Add(5*time.Minute + keepAliveJitter(tm.creds[index].ID, 10*time.Minute))
		return
	}
	if !target.After(now) {
		tm.states[index].KeepAliveDueAt = now.Add(keepAliveJitter(tm.creds[index].ID, keepAliveImmediateJitter))
		return
	}

	window := keepAliveLeadWindow
	if remaining := target.Sub(now); remaining < window {
		window = remaining
	}
	if window <= 0 {
		tm.states[index].KeepAliveDueAt = now.Add(keepAliveJitter(tm.creds[index].ID, keepAliveImmediateJitter))
		return
	}

	tm.states[index].KeepAliveDueAt = target.Add(-keepAliveJitter(tm.creds[index].ID, window))
}

func (tm *TokenManager) deferKeepAliveLocked(index int, now time.Time, delay time.Duration) {
	if index < 0 || index >= len(tm.states) {
		return
	}
	tm.states[index].KeepAliveDueAt = now.Add(delay + keepAliveJitter(tm.creds[index].ID, keepAliveImmediateJitter))
}

func (tm *TokenManager) pickKeepAliveCandidateLocked(now time.Time) int64 {
	var (
		bestID int64
		bestAt time.Time
	)
	for i := range tm.creds {
		if !tm.keepAliveEligibleLocked(i) {
			continue
		}
		state := tm.states[i]
		if state.KeepAliveDueAt.IsZero() || state.KeepAliveDueAt.After(now) {
			continue
		}
		if !state.LastUsedAt.IsZero() && now.Sub(state.LastUsedAt) < keepAliveBusyWindow {
			continue
		}
		if bestID == 0 || state.KeepAliveDueAt.Before(bestAt) {
			bestID = tm.creds[i].ID
			bestAt = state.KeepAliveDueAt
		}
	}
	return bestID
}

func (tm *TokenManager) startKeepAliveLoop() {
	go func() {
		for {
			tm.mu.Lock()
			delay := keepAlivePollDelay(tm.keepAliveEligibleCountLocked())
			tm.mu.Unlock()
			time.Sleep(delay)
			tm.runKeepAlive()
		}
	}()
}

func (tm *TokenManager) runKeepAlive() {
	now := time.Now()

	tm.mu.Lock()
	id := tm.pickKeepAliveCandidateLocked(now)
	if id != 0 {
		if idx := tm.findIndexByID(id); idx >= 0 {
			tm.deferKeepAliveLocked(idx, now, keepAliveRetryDelay)
		}
	}
	tm.mu.Unlock()

	if id == 0 {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 70*time.Second)
	defer cancel()

	cred, err := tm.ForceRefreshByID(ctx, id)
	if err != nil {
		logger.Warn("后台保活刷新失败", "credential_id", id, "err", err)
		return
	}
	logger.Info("后台保活刷新成功", "credential_id", cred.ID)
}

// refreshLockFor 为指定凭据 ID 返回独占刷新锁，惰性创建
func (tm *TokenManager) refreshLockFor(id int64) *sync.Mutex {
	tm.refreshLocksMu.Lock()
	defer tm.refreshLocksMu.Unlock()
	if lk, ok := tm.refreshLocks[id]; ok {
		return lk
	}
	lk := &sync.Mutex{}
	tm.refreshLocks[id] = lk
	return lk
}

// persistCredentials 将内存中的 creds 状态写回磁盘。
// 三种模式：
//   - 目录模式（config.CredentialsDir 非空）：每个凭据写独立 <id>-<slug>.json 文件
//   - 多凭据数组模式：整体序列化成 [] 写回 credentialsPath
//   - 单对象模式：仅 1 条时保持 {} 格式；新增到 2 条以上时自动升级为数组格式
//
// 调用方不应持有 tm.mu，内部会获取读快照后再释放锁再写文件。
func (tm *TokenManager) persistCredentials() {
	if strings.TrimSpace(tm.config.CredentialsDir) != "" {
		tm.persistCredentialsDir()
		return
	}
	if strings.TrimSpace(tm.credentialsPath) == "" {
		return
	}

	tm.mu.Lock()
	snapshot := make([]Credential, len(tm.creds))
	copy(snapshot, tm.creds)
	// 单对象模式下若凭据数超过 1，自动升级为数组格式
	if !tm.isMultipleFormat && len(snapshot) > 1 {
		tm.isMultipleFormat = true
	}
	asArray := tm.isMultipleFormat
	tm.mu.Unlock()

	var (
		data []byte
		err  error
	)
	if asArray {
		data, err = json.MarshalIndent(snapshot, "", "  ")
	} else if len(snapshot) == 1 {
		data, err = json.MarshalIndent(snapshot[0], "", "  ")
	} else {
		// 单对象模式但已经空了，写空数组
		data, err = json.MarshalIndent([]Credential{}, "", "  ")
	}
	if err != nil {
		logger.Warn("序列化凭据失败", "err", err)
		return
	}
	if err := os.WriteFile(tm.credentialsPath, data, 0o600); err != nil {
		logger.Warn("回写凭据文件失败", "path", tm.credentialsPath, "err", err)
		return
	}
	logger.Debug("已回写凭据文件", "path", tm.credentialsPath, "count", len(snapshot), "asArray", asArray)
}

// persistCredentialsDir 将每个凭据写独立文件，并清理目录里不再存在的凭据文件（以 ID 前缀识别）。
// _stats.json 与非 `<id>-` 前缀的 .json 文件不会被触碰。
func (tm *TokenManager) persistCredentialsDir() {
	dir := strings.TrimSpace(tm.config.CredentialsDir)
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		logger.Warn("创建凭据目录失败", "dir", dir, "err", err)
		return
	}

	tm.mu.Lock()
	snapshot := make([]Credential, len(tm.creds))
	copy(snapshot, tm.creds)
	tm.mu.Unlock()

	liveFiles := make(map[string]struct{}, len(snapshot))
	for _, c := range snapshot {
		name := credentialFileName(c)
		if name == "" {
			continue
		}
		liveFiles[name] = struct{}{}
		full := filepath.Join(dir, name)
		data, err := json.MarshalIndent(c, "", "  ")
		if err != nil {
			logger.Warn("序列化凭据失败", "id", c.ID, "err", err)
			continue
		}
		if err := atomicWriteFile(full, data, 0o600); err != nil {
			logger.Warn("写入凭据文件失败", "path", full, "err", err)
		}
	}

	// 清理过期文件：只删以 "<数字>-" 开头且不在 liveFiles 集合中的 .json
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(name), ".json") {
			continue
		}
		if strings.HasPrefix(name, "_") {
			continue
		}
		if idFromFilename(name) == 0 {
			continue
		}
		if _, ok := liveFiles[name]; ok {
			continue
		}
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			logger.Warn("删除过期凭据文件失败", "path", name, "err", err)
		}
	}
	logger.Debug("已同步凭据目录", "dir", dir, "count", len(snapshot))
}

// credentialFileName 生成 "<id>-<slug>.json" 形式的文件名；ID=0 返回空串
func credentialFileName(c Credential) string {
	if c.ID <= 0 {
		return ""
	}
	slug := credentialSlug(c)
	return fmt.Sprintf("%04d-%s.json", c.ID, slug)
}

// credentialSlug 生成文件名中人类可读部分；优先 email，其次 api key hash，最后 "cred"
func credentialSlug(c Credential) string {
	if s := sanitizeSlug(c.Email); s != "" {
		return s
	}
	if strings.TrimSpace(c.KiroAPIKey) != "" {
		return "api-" + sha256Short(c.KiroAPIKey, 8)
	}
	if strings.TrimSpace(c.RefreshToken) != "" {
		return "rt-" + sha256Short(c.RefreshToken, 8)
	}
	return "cred"
}

func sha256Short(s string, n int) string {
	sum := sha256.Sum256([]byte(s))
	h := hex.EncodeToString(sum[:])
	if n > len(h) {
		n = len(h)
	}
	return h[:n]
}

// sanitizeSlug 把 email/任意字符串压成文件系统安全的 slug（保留字母/数字/下划线/点/短横）
func sanitizeSlug(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	const maxLen = 48
	b := make([]byte, 0, len(s))
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b = append(b, byte(r))
		case r == '.', r == '-', r == '_':
			b = append(b, byte(r))
		case r == '@':
			b = append(b, '_', 'a', 't', '_')
		default:
			b = append(b, '_')
		}
		if len(b) >= maxLen {
			break
		}
	}
	return string(b)
}

// atomicWriteFile 通过 tmp + rename 避免并发写坏文件
func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".cred-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath)
		return err
	}
	return os.Rename(tmpPath, path)
}

func (tm *TokenManager) Candidates(model string) []int {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	indices := tm.filterCandidatesLocked(model)
	if len(indices) > 0 {
		return tm.sortCandidatesLocked(indices)
	}

	// 所有候选均不可用：若存在因刷新失败自动禁用的凭据，执行自愈（等价重启）
	healed := false
	for i := range tm.creds {
		if tm.creds[i].Disabled && tm.states[i].DisabledReason == disabledReasonTooManyFailures {
			tm.creds[i].Disabled = false
			tm.creds[i].DisabledReason = ""
			tm.states[i].DisabledReason = ""
			tm.states[i].RefreshFailureCount = 0
			tm.states[i].FailureCount = 0
			tm.states[i].Suspended = false
			tm.states[i].QuotaExhausted = false
			tm.states[i].RateLimitedUntil = time.Time{}
			tm.scheduleKeepAliveLocked(i, time.Now())
			healed = true
		}
	}
	if healed {
		logger.Warn("所有凭据均因刷新失败被自动禁用，执行自愈并重试")
		indices = tm.filterCandidatesLocked(model)
	}
	return tm.sortCandidatesLocked(indices)
}

func (tm *TokenManager) filterCandidatesLocked(model string) []int {
	isOpus := strings.Contains(strings.ToLower(model), "opus")
	indices := make([]int, 0, len(tm.creds))
	now := time.Now()
	for i := range tm.creds {
		if tm.creds[i].Disabled {
			continue
		}
		if tm.states[i].Suspended || tm.states[i].QuotaExhausted {
			continue
		}
		if !tm.states[i].RateLimitedUntil.IsZero() && now.Before(tm.states[i].RateLimitedUntil) {
			continue
		}
		if isOpus && !tm.creds[i].SupportsOpus() {
			continue
		}
		indices = append(indices, i)
	}
	return indices
}

func (tm *TokenManager) sortCandidatesLocked(indices []int) []int {
	// balanced 模式：最少使用优先（SuccessCount 升序，平局按 priority 升序）
	// priority 模式：indices 已按 priority 有序（creds 插入时就已排序）
	if strings.EqualFold(tm.loadBalancing, "balanced") {
		sort.SliceStable(indices, func(a, b int) bool {
			ia, ib := indices[a], indices[b]
			if tm.states[ia].SuccessCount != tm.states[ib].SuccessCount {
				return tm.states[ia].SuccessCount < tm.states[ib].SuccessCount
			}
			return tm.creds[ia].Priority < tm.creds[ib].Priority
		})
	}
	return indices
}

func (tm *TokenManager) Acquire(ctx context.Context, index int, forceRefresh bool) (Credential, string, error) {
	tm.mu.Lock()
	if index < 0 || index >= len(tm.creds) {
		tm.mu.Unlock()
		return Credential{}, "", fmt.Errorf("凭据索引越界")
	}
	cred := tm.creds[index]
	tm.mu.Unlock()
	logger.Debug("选中凭据", "credential_id", cred.ID, "auth", effectiveAuthMethod(cred), "priority", cred.Priority)

	if cred.IsAPIKeyCredential() {
		if strings.TrimSpace(cred.KiroAPIKey) == "" {
			return Credential{}, "", fmt.Errorf("API Key 凭据缺少 kiroApiKey")
		}
		return cred, cred.KiroAPIKey, nil
	}

	if !forceRefresh && cred.AccessToken != "" && !tokenExpiringSoon(cred.ExpiresAt) {
		logger.Debug("复用现有 access token", "credential_id", cred.ID)
		return cred, cred.AccessToken, nil
	}

	lk := tm.refreshLockFor(cred.ID)
	lk.Lock()
	defer lk.Unlock()

	tm.mu.Lock()
	cred = tm.creds[index]
	tm.mu.Unlock()

	if !forceRefresh && cred.AccessToken != "" && !tokenExpiringSoon(cred.ExpiresAt) {
		logger.Debug("token 已被并发请求刷新", "credential_id", cred.ID)
		return cred, cred.AccessToken, nil
	}

	logger.Info("开始刷新 token", "credential_id", cred.ID, "auth", effectiveAuthMethod(cred), "force", forceRefresh)
	refreshed, err := refreshCredential(ctx, tm.config, cred)
	if err != nil {
		var permanent *PermanentRefreshError
		if errors.As(err, &permanent) {
			tm.mu.Lock()
			tm.creds[index].Disabled = true
			tm.creds[index].DisabledReason = "invalid_grant"
			tm.states[index].DisabledReason = "invalid_grant"
			tm.states[index].KeepAliveDueAt = time.Time{}
			tm.mu.Unlock()
			tm.persistCredentials()
			return Credential{}, "", err
		}

		tm.mu.Lock()
		tm.states[index].RefreshFailureCount++
		count := tm.states[index].RefreshFailureCount
		if count >= maxRefreshFailuresPerCredential {
			tm.creds[index].Disabled = true
			tm.creds[index].DisabledReason = disabledReasonTooManyFailures
			tm.states[index].DisabledReason = disabledReasonTooManyFailures
			tm.states[index].KeepAliveDueAt = time.Time{}
			logger.Warn("凭据连续刷新失败，自动禁用（可自愈）", "credential_id", cred.ID, "count", count)
		}
		tm.mu.Unlock()
		if count >= maxRefreshFailuresPerCredential {
			tm.persistCredentials()
		}
		return Credential{}, "", err
	}

	tm.mu.Lock()
	tm.creds[index] = refreshed
	tm.states[index].LastFailure = ""
	tm.states[index].RefreshFailureCount = 0
	tm.scheduleKeepAliveLocked(index, time.Now())
	cred = tm.creds[index]
	tm.mu.Unlock()
	tm.persistCredentials()
	return cred, cred.AccessToken, nil
}

func (tm *TokenManager) ForceRefresh(ctx context.Context, index int) (Credential, string, error) {
	return tm.Acquire(ctx, index, true)
}

func (tm *TokenManager) RefreshAll(ctx context.Context) {
	indices := tm.Candidates("")
	for _, idx := range indices {
		cred, _, err := tm.ForceRefresh(ctx, idx)
		if err != nil {
			logger.Warn("启动预刷新失败", "credential_index", idx, "err", err)
			continue
		}
		logger.Info("启动预刷新成功", "credential_id", cred.ID)
	}
}

func (tm *TokenManager) MarkSuspended(index int, reason string) {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	if index < 0 || index >= len(tm.states) {
		return
	}
	st := &tm.states[index]
	wasSuspended := st.Suspended
	st.Suspended = true
	st.QuotaExhausted = false
	st.LastFailure = reason
	st.KeepAliveDueAt = time.Time{}
	if !wasSuspended || st.SuspendedCheckDueAt.IsZero() {
		tm.scheduleSuspendedRecoveryLocked(index, time.Now())
	}
}

func (tm *TokenManager) MarkQuotaExhausted(index int, reason string) {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	if index < 0 || index >= len(tm.states) {
		return
	}
	st := &tm.states[index]
	st.Suspended = false
	st.QuotaExhausted = true
	st.LastFailure = reason
	st.KeepAliveDueAt = time.Time{}
	tm.clearSuspendedRecoveryLocked(index)
}

func (tm *TokenManager) MarkRateLimited(index int, cooldown time.Duration, reason string) {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	if index < 0 || index >= len(tm.states) {
		return
	}
	until := time.Now().Add(cooldown)
	if until.After(tm.states[index].RateLimitedUntil) {
		tm.states[index].RateLimitedUntil = until
	}
	tm.states[index].LastFailure = reason
	tm.states[index].KeepAliveDueAt = until
}

func (tm *TokenManager) MarkRateLimitedByID(id int64, cooldown time.Duration, reason string) bool {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	idx := tm.findIndexByID(id)
	if idx < 0 || tm.creds[idx].Disabled {
		return false
	}
	until := time.Now().Add(cooldown)
	if until.After(tm.states[idx].RateLimitedUntil) {
		tm.states[idx].RateLimitedUntil = until
	}
	tm.states[idx].LastFailure = reason
	tm.states[idx].KeepAliveDueAt = until
	return true
}

func (tm *TokenManager) ClearRuntimeFailure(index int) {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	if index < 0 || index >= len(tm.states) {
		return
	}
	tm.states[index].LastFailure = ""
	tm.states[index].RateLimitedUntil = time.Time{}
}

func (tm *TokenManager) MarkHealthyByID(id int64, subscriptionTitle string) bool {
	tm.mu.Lock()
	idx := tm.findIndexByID(id)
	if idx < 0 {
		tm.mu.Unlock()
		return false
	}
	changed := false
	if strings.TrimSpace(subscriptionTitle) != "" && tm.creds[idx].SubscriptionTitle != subscriptionTitle {
		tm.creds[idx].SubscriptionTitle = subscriptionTitle
		changed = true
	}
	if tm.creds[idx].Disabled && isInvalidDisabledReason(tm.creds[idx].DisabledReason) {
		tm.creds[idx].Disabled = false
		tm.creds[idx].DisabledReason = ""
		tm.states[idx].DisabledReason = ""
		changed = true
	}
	st := &tm.states[idx]
	if st.Suspended || st.QuotaExhausted || !st.RateLimitedUntil.IsZero() || st.RefreshFailureCount != 0 || st.FailureCount != 0 || st.LastFailure != "" {
		st.Suspended = false
		st.QuotaExhausted = false
		st.RateLimitedUntil = time.Time{}
		st.RefreshFailureCount = 0
		st.FailureCount = 0
		st.LastFailure = ""
		tm.clearSuspendedRecoveryLocked(idx)
		changed = true
	}
	tm.scheduleKeepAliveLocked(idx, time.Now())
	tm.mu.Unlock()
	return changed
}

func (tm *TokenManager) SuspendedCredentialIDs() []int64 {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	ids := make([]int64, 0)
	for i, st := range tm.states {
		if i >= len(tm.creds) {
			continue
		}
		if tm.creds[i].Disabled || !st.Suspended {
			continue
		}
		ids = append(ids, tm.creds[i].ID)
	}
	return ids
}

func (tm *TokenManager) DueSuspendedCredentialIDs(now time.Time) []int64 {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	ids := make([]int64, 0)
	for i, st := range tm.states {
		if i >= len(tm.creds) {
			continue
		}
		if tm.creds[i].Disabled || !st.Suspended {
			continue
		}
		if st.SuspendedCheckDueAt.IsZero() || !st.SuspendedCheckDueAt.After(now) {
			ids = append(ids, tm.creds[i].ID)
		}
	}
	return ids
}

func (tm *TokenManager) RecoverSuspendedByID(id int64) bool {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	idx := tm.findIndexByID(id)
	if idx < 0 || tm.creds[idx].Disabled || !tm.states[idx].Suspended {
		return false
	}
	tm.states[idx].Suspended = false
	tm.states[idx].QuotaExhausted = false
	tm.states[idx].FailureCount = 0
	tm.states[idx].LastFailure = ""
	tm.states[idx].RateLimitedUntil = time.Time{}
	tm.clearSuspendedRecoveryLocked(idx)
	tm.scheduleKeepAliveLocked(idx, time.Now())
	return true
}

func (tm *TokenManager) MarkQuotaExhaustedByID(id int64, reason string) bool {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	idx := tm.findIndexByID(id)
	if idx < 0 || tm.creds[idx].Disabled {
		return false
	}
	tm.states[idx].Suspended = false
	tm.states[idx].QuotaExhausted = true
	tm.states[idx].LastFailure = reason
	tm.states[idx].KeepAliveDueAt = time.Time{}
	tm.clearSuspendedRecoveryLocked(idx)
	return true
}

func (tm *TokenManager) MarkSuspendedCheckedByID(id int64) bool {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	idx := tm.findIndexByID(id)
	if idx < 0 {
		return false
	}
	tm.states[idx].SuspendedCheckedAt = time.Now()
	return true
}

func (tm *TokenManager) DeferSuspendedRecoveryByID(id int64) bool {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	idx := tm.findIndexByID(id)
	if idx < 0 || tm.creds[idx].Disabled || !tm.states[idx].Suspended {
		return false
	}
	tm.deferSuspendedRecoveryLocked(idx, time.Now())
	return true
}

func (tm *TokenManager) RuntimeState(index int) credentialRuntimeState {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	if index < 0 || index >= len(tm.states) {
		return credentialRuntimeState{}
	}
	return tm.states[index]
}

func (tm *TokenManager) suspendedRecoveryBaseInterval() time.Duration {
	seconds := tm.config.SuspendedRecoveryIntervalSeconds
	if seconds <= 0 {
		seconds = 300
	}
	if seconds < 60 {
		seconds = 60
	}
	return time.Duration(seconds) * time.Second
}

func (tm *TokenManager) scheduleSuspendedRecoveryLocked(index int, now time.Time) {
	if index < 0 || index >= len(tm.states) {
		return
	}
	backoff := tm.suspendedRecoveryBaseInterval()
	tm.states[index].SuspendedBackoff = backoff
	tm.states[index].SuspendedCheckDueAt = now.Add(backoff)
}

func (tm *TokenManager) deferSuspendedRecoveryLocked(index int, now time.Time) {
	if index < 0 || index >= len(tm.states) {
		return
	}
	base := tm.suspendedRecoveryBaseInterval()
	backoff := tm.states[index].SuspendedBackoff
	if backoff < base {
		backoff = base
	} else {
		backoff *= 2
		maxBackoff := suspendedRecoveryMaxBackoff
		if maxBackoff < base {
			maxBackoff = base
		}
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
	tm.states[index].SuspendedBackoff = backoff
	tm.states[index].SuspendedCheckDueAt = now.Add(backoff)
}

func (tm *TokenManager) clearSuspendedRecoveryLocked(index int) {
	if index < 0 || index >= len(tm.states) {
		return
	}
	tm.states[index].SuspendedCheckDueAt = time.Time{}
	tm.states[index].SuspendedBackoff = 0
}

func refreshCredential(ctx context.Context, cfg Config, cred Credential) (Credential, error) {
	if cred.IsAPIKeyCredential() {
		return cred, nil
	}
	if strings.TrimSpace(cred.RefreshToken) == "" {
		return cred, fmt.Errorf("缺少 refreshToken")
	}

	switch effectiveAuthMethod(cred) {
	case "idc":
		return refreshIDCToken(ctx, cfg, cred)
	default:
		return refreshSocialToken(ctx, cfg, cred)
	}
}

func tokenExpiringSoon(expiresAt string) bool {
	if strings.TrimSpace(expiresAt) == "" {
		return true
	}
	t, err := time.Parse(time.RFC3339, expiresAt)
	if err != nil {
		return true
	}
	return time.Now().Add(10 * time.Minute).After(t)
}

func deriveMachineID(seed string) string {
	sum := sha256.Sum256([]byte(seed))
	return hex.EncodeToString(sum[:])
}

// MarkSuccess 记录成功调用（供 Provider 在 2xx 时调用）
func (tm *TokenManager) MarkSuccess(index int) {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	if index < 0 || index >= len(tm.states) {
		return
	}
	tm.states[index].SuccessCount++
	tm.states[index].LastUsedAt = time.Now()
	tm.states[index].FailureCount = 0
	if index < len(tm.creds) {
		tm.currentID = tm.creds[index].ID
	}
	tm.statsDirty = true
}

// MarkFailureIncrement 记录一次失败（非 suspend/quota/rate，通用计数）
func (tm *TokenManager) MarkFailureIncrement(index int) {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	if index < 0 || index >= len(tm.states) {
		return
	}
	tm.states[index].FailureCount++
}

// rebuildStatesLocked 根据当前 creds 顺序同步 states；假定已持锁
func (tm *TokenManager) rebuildStatesLocked() {
	if len(tm.states) == len(tm.creds) {
		return
	}
	// 按 ID 建索引
	byID := make(map[int64]credentialRuntimeState, len(tm.states))
	for i, st := range tm.states {
		if i < len(tm.creds) {
			byID[tm.creds[i].ID] = st
		}
	}
	newStates := make([]credentialRuntimeState, len(tm.creds))
	for i, c := range tm.creds {
		if st, ok := byID[c.ID]; ok {
			newStates[i] = st
		}
	}
	tm.states = newStates
}

// ============================================================================
// 统计数据持久化（success_count / last_used_at）
// ============================================================================
