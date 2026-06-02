package streaming

import "testing"

func TestFindRealThinkingStartTag(t *testing.T) {
	cases := []struct {
		buf  string
		want int
	}{
		{"hello <thinking> world", 6},
		{"no tag here", -1},
		{"`<thinking>` quoted should skip", -1},
		{"foo `<thinking>` bar <thinking>", 21},
	}
	for _, tc := range cases {
		if got := findRealThinkingStartTag(tc.buf); got != tc.want {
			t.Errorf("findRealThinkingStartTag(%q) = %d, want %d", tc.buf, got, tc.want)
		}
	}
}

func TestFindRealThinkingEndTagWithSuffix(t *testing.T) {
	cases := []struct {
		buf  string
		want int
	}{
		{"abc</thinking>\n\nmore", 3},
		{"abc</thinking>", -1},       // 后续字节不足
		{"abc</thinking>x", -1},      // 不是 \n\n
		{"foo`</thinking>`\n\n", -1}, // 被引号包裹
	}
	for _, tc := range cases {
		if got := findRealThinkingEndTagWithSuffix(tc.buf); got != tc.want {
			t.Errorf("findRealThinkingEndTagWithSuffix(%q) = %d, want %d", tc.buf, got, tc.want)
		}
	}
}

func TestLongestSuffixPrefixOverlap(t *testing.T) {
	cases := []struct {
		buffer string
		tag    string
		want   int
	}{
		{"hello<thi", "<thinking>", 4},
		{"hello", "<thinking>", 0},
		{"abc<", "<thinking>", 1},
		{"", "<thinking>", 0},
	}
	for _, tc := range cases {
		if got := longestSuffixPrefixOverlap(tc.buffer, tc.tag); got != tc.want {
			t.Errorf("longestSuffixPrefixOverlap(%q,%q) = %d, want %d", tc.buffer, tc.tag, got, tc.want)
		}
	}
}

func TestSafeFlushPrefix(t *testing.T) {
	flush, keep := safeFlushPrefix("hello<thi", "<thinking>")
	if flush != "hello" || keep != "<thi" {
		t.Errorf("flush=%q keep=%q", flush, keep)
	}
	flush, keep = safeFlushPrefix("", "<thinking>")
	if flush != "" || keep != "" {
		t.Errorf("empty: flush=%q keep=%q", flush, keep)
	}
	flush, keep = safeFlushPrefix("plain text", "<thinking>")
	if flush != "plain text" || keep != "" {
		t.Errorf("no overlap: flush=%q keep=%q", flush, keep)
	}
}
