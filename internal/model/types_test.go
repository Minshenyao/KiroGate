package model

import "testing"

func TestMapModelAliases(t *testing.T) {
	cases := map[string]string{
		"claude-sonnet-4-5-20250929": "claude-sonnet-4.5",
		"claude-sonnet-4-5":          "claude-sonnet-4.5",
		"claude-sonnet-4.5":          "claude-sonnet-4.5",
		"sonnet-4.5":                 "claude-sonnet-4.5",
		"sonnet4.5":                  "claude-sonnet-4.5",
		"sonnet-4-5":                 "claude-sonnet-4.5",
		"sonnet_45":                  "claude-sonnet-4.5",
		"claude.opus.4.5":            "claude-opus-4.5",
		"opus-4-6":                   "claude-opus-4.6",
		"opus46":                     "claude-opus-4.6",
		"claude-haiku-4-5-20251001":  "claude-haiku-4.5",
		"haiku-4.5":                  "claude-haiku-4.5",
		"haiku4.5":                   "claude-haiku-4.5",
		"haiku_45":                   "claude-haiku-4.5",
		"kaiku-4.5":                  "claude-haiku-4.5",
		"kaiku45":                    "claude-haiku-4.5",
	}

	for input, want := range cases {
		got, ok := MapModel(input)
		if !ok {
			t.Fatalf("MapModel(%q) 返回 ok=false", input)
		}
		if got != want {
			t.Fatalf("MapModel(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestMapModelUnknown(t *testing.T) {
	if got, ok := MapModel("claude-unknown-4.5"); ok || got != "" {
		t.Fatalf("MapModel(unknown) = %q, %v, want empty false", got, ok)
	}
}

func TestSupportedModelsIncludeAliases(t *testing.T) {
	want := map[string]bool{
		"claude-sonnet-4-5": false,
		"sonnet-4.5":        false,
		"sonnet4.5":         false,
		"sonnet-4-5":        false,
		"claude-haiku-4-5":  false,
		"haiku-4.5":         false,
		"haiku4.5":          false,
		"haiku-4-5":         false,
	}

	for _, model := range SupportedModels() {
		if _, ok := want[model.ID]; ok {
			want[model.ID] = true
		}
	}

	for id, found := range want {
		if !found {
			t.Fatalf("SupportedModels() 缺少别名 %q", id)
		}
	}
}
