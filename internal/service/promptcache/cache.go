// Package promptcache 实现中转层提示词缓存（无外部依赖）。
//
// Kiro 上游不下发 cache_creation / cache_read token 字段，所以这里在中转层基于
// 请求体里的 cache_control 断点自行计费：按 Anthropic 协议（最多 4 个断点，每个
// 断点对应一个累加前缀段）逐段判断命中：
//
//   - 命中最深的某段 → 该段累计 token 总数 = cache_read_input_tokens
//   - 比命中段更深、本次新出现的段 → 它们的 token 总数 = cache_creation_input_tokens
//   - 完全 miss → cache_creation = 全部段 tokens，cache_read = 0
//
// 内存 + JSON 落盘：每分钟一次写盘，启动时读回并丢弃过期记录。不依赖任何外部 KV。
package promptcache

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/anthropics/kiro-api-go/internal/model"
	"github.com/anthropics/kiro-api-go/internal/service/tokens"
)

const (
	// defaultCapacity 条目上限，防止内存无限增长
	defaultCapacity = 4096
	// maxTTLSecs 最长 TTL（1h，与 Anthropic ttl="1h" 对齐）
	maxTTLSecs = 3600
	// defaultTTLSecs 默认 TTL（5min，ephemeral 默认值）
	defaultTTLSecs = 5 * 60
)

type entry struct {
	Tokens    uint32 `json:"tokens"`
	ExpiresAt int64  `json:"expiresAt"`
	LastHitAt int64  `json:"lastHitAt"`
}

// Cache 进程内提示词缓存
type Cache struct {
	mu          sync.Mutex
	entries     map[uint64]entry
	persistPath string
	dirty       bool
}

// New 创建一个 Cache；persistPath 非空时自动从该文件加载历史记录（丢弃过期项）。
func New(persistPath string) *Cache {
	c := &Cache{
		entries:     make(map[uint64]entry),
		persistPath: persistPath,
	}
	if persistPath != "" {
		if data, err := os.ReadFile(persistPath); err == nil {
			var loaded map[uint64]entry
			if json.Unmarshal(data, &loaded) == nil {
				now := nowSecs()
				for k, v := range loaded {
					if v.ExpiresAt > now {
						c.entries[k] = v
					}
				}
			}
		}
	}
	return c
}

// ComputeCacheUsage 计算本次请求的 (cache_creation, cache_read) token，并把所有断点
// 写回缓存刷新 TTL。没有任何 cache_control 断点时直接返回 (0, 0) 且不写入。
func (c *Cache) ComputeCacheUsage(req *model.MessagesRequest) (int, int) {
	if c == nil {
		return 0, 0
	}
	segs := c.extractSegments(req)
	if len(segs) == 0 {
		return 0, 0
	}

	hashes := make([]uint64, len(segs))
	toks := make([]uint32, len(segs))
	for i, s := range segs {
		hashes[i] = s.hash
		t := s.cumTokens
		if t < 0 {
			t = 0
		}
		toks[i] = uint32(t)
	}

	hits := c.lookup(hashes, toks)
	deepestHit := -1
	for i, hit := range hits {
		if hit {
			deepestHit = i
		}
	}

	total := segs[len(segs)-1].cumTokens
	var creation, read int
	if deepestHit >= 0 {
		read = segs[deepestHit].cumTokens
		creation = total - read
		if creation < 0 {
			creation = 0
		}
	} else {
		creation = total
		read = 0
	}

	for i, s := range segs {
		c.record(s.hash, toks[i], s.ttl)
	}
	return creation, read
}

// FlushToDisk 把当前快照写到 persistPath（仅在有变更时实际落盘）。
func (c *Cache) FlushToDisk() {
	if c == nil || c.persistPath == "" {
		return
	}
	c.mu.Lock()
	if !c.dirty {
		c.mu.Unlock()
		return
	}
	c.dirty = false
	snapshot := make(map[uint64]entry, len(c.entries))
	for k, v := range c.entries {
		snapshot[k] = v
	}
	c.mu.Unlock()

	data, err := json.Marshal(snapshot)
	if err != nil {
		return
	}
	if dir := filepath.Dir(c.persistPath); dir != "" && dir != "." {
		_ = os.MkdirAll(dir, 0o700)
	}
	_ = os.WriteFile(c.persistPath, data, 0o600)
}

// StartBackground 启动后台周期任务：每分钟清理过期条目并落盘。
func (c *Cache) StartBackground() {
	if c == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			c.evictExpired()
			c.FlushToDisk()
		}
	}()
}

func (c *Cache) lookup(hashes []uint64, _ []uint32) []bool {
	now := nowSecs()
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]bool, len(hashes))
	for i, h := range hashes {
		if e, ok := c.entries[h]; ok && e.ExpiresAt > now {
			e.LastHitAt = now
			c.entries[h] = e
			out[i] = true
		}
	}
	return out
}

func (c *Cache) record(hash uint64, tok uint32, ttl int64) {
	if ttl < 60 {
		ttl = 60
	}
	if ttl > maxTTLSecs {
		ttl = maxTTLSecs
	}
	now := nowSecs()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[hash] = entry{Tokens: tok, ExpiresAt: now + ttl, LastHitAt: now}
	c.dirty = true
	if len(c.entries) > defaultCapacity {
		c.evictLRULocked(len(c.entries) - defaultCapacity)
	}
}

// evictLRULocked 按 LastHitAt 淘汰最旧的 n 条；调用方须持锁。
func (c *Cache) evictLRULocked(n int) {
	type kv struct {
		key uint64
		at  int64
	}
	victims := make([]kv, 0, len(c.entries))
	for k, v := range c.entries {
		victims = append(victims, kv{k, v.LastHitAt})
	}
	sort.Slice(victims, func(a, b int) bool { return victims[a].at < victims[b].at })
	for i := 0; i < n && i < len(victims); i++ {
		delete(c.entries, victims[i].key)
	}
}

func (c *Cache) evictExpired() {
	now := nowSecs()
	c.mu.Lock()
	defer c.mu.Unlock()
	before := len(c.entries)
	for k, v := range c.entries {
		if v.ExpiresAt <= now {
			delete(c.entries, k)
		}
	}
	if len(c.entries) != before {
		c.dirty = true
	}
}

// segment 协议层提取的一个"段"：从请求开头累计到本断点的所有内容。
type segment struct {
	hash      uint64
	cumTokens int
	ttl       int64
}

// extractSegments 按 tools → system → messages 顺序提取断点段，与 Anthropic 拼接
// prompt 的顺序一致。累计 token 数随处理顺序累加，永远是当前位置的前缀总量。
func (c *Cache) extractSegments(req *model.MessagesRequest) []segment {
	var buf bytes.Buffer
	cum := 0
	var segs []segment

	feed := func(text string) {
		buf.WriteString(text)
		cum += tokens.CountTokensText(text)
	}
	commit := func(cc *model.CacheControl) {
		sum := sha256.Sum256(buf.Bytes())
		h := binary.BigEndian.Uint64(sum[:8])
		segs = append(segs, segment{hash: h, cumTokens: cum, ttl: parseTTL(cc.TTL)})
	}

	for i := range req.Tools {
		feed(toolSignature(&req.Tools[i]))
		if req.Tools[i].CacheControl != nil {
			commit(req.Tools[i].CacheControl)
		}
	}

	for i := range req.System {
		feed(systemSignature(&req.System[i]))
		if req.System[i].CacheControl != nil {
			commit(req.System[i].CacheControl)
		}
	}

	for i := range req.Messages {
		feed(req.Messages[i].Role)
		raw := req.Messages[i].Content
		if len(raw) == 0 {
			continue
		}
		var asString string
		if json.Unmarshal(raw, &asString) == nil {
			feed(asString)
			continue
		}
		var blocks []model.ContentBlock
		if json.Unmarshal(raw, &blocks) == nil {
			for j := range blocks {
				feed(blockSignature(&blocks[j]))
				if blocks[j].CacheControl != nil {
					commit(blocks[j].CacheControl)
				}
			}
		}
	}

	return segs
}

// toolSignature 把 name + description + input_schema 序列化为稳定文本。
// Go 的 json.Marshal 对 map 按 key 字典序输出，保证签名可复现。
func toolSignature(t *model.AnthropicTool) string {
	schema, _ := json.Marshal(t.InputSchema)
	return "tool:" + t.Name + "|" + t.Description + "|" + string(schema)
}

func systemSignature(s *model.SystemMessage) string {
	return "sys:" + s.Text
}

// blockSignature 仅 text/thinking 参与签名；image 等二进制不计入，避免大 base64 撑爆估算。
func blockSignature(b *model.ContentBlock) string {
	return "block:" + b.Type + "|" + b.Text + "|" + b.Thinking
}

// parseTTL 解析 cache_control 的 ttl 字符串（"5m" / "1h"）→ 秒。
func parseTTL(ttl string) int64 {
	switch strings.ToLower(strings.TrimSpace(ttl)) {
	case "1h":
		return 3600
	case "5m":
		return 300
	default:
		return defaultTTLSecs
	}
}

func nowSecs() int64 {
	return time.Now().Unix()
}
