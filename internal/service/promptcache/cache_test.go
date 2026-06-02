package promptcache

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthropics/kiro-api-go/internal/model"
)

func systemBreakpointReq() *model.MessagesRequest {
	return &model.MessagesRequest{
		Model:     "claude-sonnet-4-5-20250929",
		MaxTokens: 32,
		Messages: []model.Message{
			{Role: "user", Content: json.RawMessage(`"Hello"`)},
		},
		System: model.SystemMessages{
			{
				Text:         strings.Repeat("You are a helpful assistant. ", 100),
				CacheControl: &model.CacheControl{Type: "ephemeral"},
			},
		},
	}
}

func TestComputeCacheUsageFirstMissThenHit(t *testing.T) {
	c := New("")
	req := systemBreakpointReq()

	cc1, cr1 := c.ComputeCacheUsage(req)
	if cc1 <= 0 {
		t.Fatalf("首次调用应写入缓存，cache_creation=%d", cc1)
	}
	if cr1 != 0 {
		t.Fatalf("首次调用 cache_read 应为 0，得到 %d", cr1)
	}

	cc2, cr2 := c.ComputeCacheUsage(req)
	if cc2 != 0 {
		t.Fatalf("第二次相同请求不应再创建，cache_creation=%d", cc2)
	}
	if cr2 <= 0 {
		t.Fatalf("第二次应命中，cache_read=%d", cr2)
	}
	if cc1 != cr2 {
		t.Fatalf("命中读取应等于首次创建：%d vs %d", cc1, cr2)
	}
}

func TestComputeCacheUsageNoBreakpoints(t *testing.T) {
	c := New("")
	req := &model.MessagesRequest{
		Model:     "x",
		MaxTokens: 8,
		Messages: []model.Message{
			{Role: "user", Content: json.RawMessage(`"Hello"`)},
		},
	}
	cc, cr := c.ComputeCacheUsage(req)
	if cc != 0 || cr != 0 {
		t.Fatalf("无断点应返回 (0,0)，得到 (%d,%d)", cc, cr)
	}
}

func TestNilCacheSafe(t *testing.T) {
	var c *Cache
	cc, cr := c.ComputeCacheUsage(systemBreakpointReq())
	if cc != 0 || cr != 0 {
		t.Fatalf("nil cache 应返回 (0,0)，得到 (%d,%d)", cc, cr)
	}
}

func TestToolSignatureStableAcrossKeyOrder(t *testing.T) {
	a := &model.AnthropicTool{
		Name:        "my_tool",
		Description: "desc",
		InputSchema: map[string]any{"required": []any{}, "properties": map[string]any{}, "type": "object"},
	}
	b := &model.AnthropicTool{
		Name:        "my_tool",
		Description: "desc",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{}, "required": []any{}},
	}
	if toolSignature(a) != toolSignature(b) {
		t.Fatal("逻辑等价、key 顺序不同的 schema 必须产生相同签名")
	}
}

func TestFlushAndReloadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prompt_cache.json")
	c := New(path)
	req := systemBreakpointReq()
	c.ComputeCacheUsage(req)
	c.FlushToDisk()

	c2 := New(path)
	_, cr := c2.ComputeCacheUsage(req)
	if cr <= 0 {
		t.Fatalf("从磁盘重建后应命中，cache_read=%d", cr)
	}
}

func TestParseTTL(t *testing.T) {
	cases := map[string]int64{"1h": 3600, "5m": 300, "": 300, "garbage": 300}
	for in, want := range cases {
		if got := parseTTL(in); got != want {
			t.Fatalf("parseTTL(%q)=%d want %d", in, got, want)
		}
	}
}
