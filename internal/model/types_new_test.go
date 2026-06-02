package model

import "testing"

func TestMapModelNewVersions(t *testing.T) {
	cases := map[string]string{
		"claude-opus-4-8":            "claude-opus-4.8",
		"claude-opus-4.8":            "claude-opus-4.8",
		"claude-opus-4-7":            "claude-opus-4.7",
		"opus-4.7":                   "claude-opus-4.7",
		"claude-sonnet-4-8":          "claude-sonnet-4.8",
		"sonnet-4.8":                 "claude-sonnet-4.8",
		"claude-opus-4-8-thinking":   "claude-opus-4.8",
		"claude-sonnet-4-8-thinking": "claude-sonnet-4.8",
		// 带日期后缀的旧版本仍应正确匹配，不被新版本号误命中
		"claude-opus-4-5-20251101": "claude-opus-4.5",
	}
	for input, want := range cases {
		got, ok := MapModel(input)
		if !ok || got != want {
			t.Fatalf("MapModel(%q) = %q, %v, want %q", input, got, ok, want)
		}
	}
}

func TestContextWindowSizeNewModels(t *testing.T) {
	oneM := []string{
		"claude-opus-4-8", "claude-opus-4-7", "claude-opus-4-6",
		"claude-sonnet-4-8", "claude-sonnet-4-6",
	}
	for _, m := range oneM {
		if got := ContextWindowSize(m); got != 1000000 {
			t.Fatalf("ContextWindowSize(%q)=%d want 1000000", m, got)
		}
	}

	twoH := []string{
		"claude-opus-4-5-20251101", "claude-sonnet-4-5-20250929",
		"claude-haiku-4-5-20251001", "unknown-model",
	}
	for _, m := range twoH {
		if got := ContextWindowSize(m); got != 200000 {
			t.Fatalf("ContextWindowSize(%q)=%d want 200000", m, got)
		}
	}
}

func TestSupportedModelsIncludeNewIDs(t *testing.T) {
	want := map[string]bool{
		"claude-opus-4-8":            false,
		"claude-opus-4-8-thinking":   false,
		"claude-opus-4-7":            false,
		"claude-sonnet-4-8":          false,
		"claude-sonnet-4-8-thinking": false,
	}
	for _, m := range SupportedModels() {
		if _, ok := want[m.ID]; ok {
			want[m.ID] = true
		}
	}
	for id, found := range want {
		if !found {
			t.Fatalf("SupportedModels() 缺少新模型 %q", id)
		}
	}
}
