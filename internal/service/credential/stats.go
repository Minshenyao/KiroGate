package credential

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type statsEntry struct {
	ID           int64  `json:"id"`
	SuccessCount uint64 `json:"success_count"`
	LastUsedAt   string `json:"last_used_at,omitempty"`
}

func (tm *TokenManager) statsPath() string {
	if dir := strings.TrimSpace(tm.config.CredentialsDir); dir != "" {
		return filepath.Join(dir, "_stats.json")
	}
	if tm.credentialsPath == "" {
		return ""
	}
	dir := filepath.Dir(tm.credentialsPath)
	return filepath.Join(dir, "stats.json")
}

func (tm *TokenManager) loadStats() {
	path := tm.statsPath()
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			logger.Warn("读取统计数据失败", "path", path, "err", err)
		}
		return
	}
	var entries []statsEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		logger.Warn("解析统计数据失败", "path", path, "err", err)
		return
	}

	tm.mu.Lock()
	defer tm.mu.Unlock()
	byID := make(map[int64]statsEntry, len(entries))
	for _, e := range entries {
		byID[e.ID] = e
	}
	for i, c := range tm.creds {
		if e, ok := byID[c.ID]; ok {
			tm.states[i].SuccessCount = e.SuccessCount
			if e.LastUsedAt != "" {
				if t, err := time.Parse(time.RFC3339, e.LastUsedAt); err == nil {
					tm.states[i].LastUsedAt = t
				}
			}
		}
	}
	logger.Info("已加载统计数据", "path", path, "entries", len(entries))
}

func (tm *TokenManager) saveStats() error {
	path := tm.statsPath()
	if path == "" {
		return nil
	}
	tm.mu.Lock()
	entries := make([]statsEntry, 0, len(tm.creds))
	for i, c := range tm.creds {
		e := statsEntry{
			ID:           c.ID,
			SuccessCount: tm.states[i].SuccessCount,
		}
		if !tm.states[i].LastUsedAt.IsZero() {
			e.LastUsedAt = tm.states[i].LastUsedAt.UTC().Format(time.RFC3339)
		}
		entries = append(entries, e)
	}
	tm.mu.Unlock()

	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		return err
	}
	logger.Debug("已保存统计数据", "path", path, "entries", len(entries))
	return nil
}

func (tm *TokenManager) FlushStats() {
	tm.mu.Lock()
	dirty := tm.statsDirty
	tm.statsDirty = false
	tm.lastStatsSave = time.Now()
	tm.mu.Unlock()
	if dirty {
		if err := tm.saveStats(); err != nil {
			logger.Warn("保存统计数据失败", "err", err)
		}
	}
}

// startStatsFlusher 启动后台 goroutine，定期检查 statsDirty 并落盘
func (tm *TokenManager) startStatsFlusher() {
	go func() {
		ticker := time.NewTicker(statsDebounceInterval)
		defer ticker.Stop()
		for range ticker.C {
			tm.FlushStats()
		}
	}()
}
