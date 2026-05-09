package streaming

import "strings"

const (
	thinkingStartTag   = "<thinking>"
	thinkingEndTag     = "</thinking>\n\n"
	thinkingEndTagBare = "</thinking>"
)

var thinkingQuoteChars = map[byte]struct{}{
	'`': {}, '"': {}, '\'': {}, '\\': {}, '#': {}, '!': {}, '@': {}, '$': {},
	'%': {}, '^': {}, '&': {}, '*': {}, '(': {}, ')': {}, '-': {}, '_': {},
	'=': {}, '+': {}, '[': {}, ']': {}, '{': {}, '}': {}, ';': {}, ':': {},
	'<': {}, '>': {}, ',': {}, '.': {}, '?': {}, '/': {},
}

func isThinkingQuoteChar(buffer string, pos int) bool {
	if pos < 0 || pos >= len(buffer) {
		return false
	}
	_, ok := thinkingQuoteChars[buffer[pos]]
	return ok
}

// 查找真正的 <thinking> 开始标签（跳过被引号字符包裹的）
func findRealThinkingStartTag(buffer string) int {
	const tag = thinkingStartTag
	start := 0
	for {
		rel := strings.Index(buffer[start:], tag)
		if rel < 0 {
			return -1
		}
		abs := start + rel
		beforeQuoted := abs > 0 && isThinkingQuoteChar(buffer, abs-1)
		afterQuoted := isThinkingQuoteChar(buffer, abs+len(tag))
		if !beforeQuoted && !afterQuoted {
			return abs
		}
		start = abs + 1
	}
}

// 查找真正的 </thinking> 结束标签，要求后跟 \n\n（不被引号包裹）
// 当标签后内容不足以判断（< 2 字节）时返回 -1，调用方应保留末尾字节等待更多数据。
func findRealThinkingEndTagWithSuffix(buffer string) int {
	const tag = thinkingEndTagBare
	start := 0
	for {
		rel := strings.Index(buffer[start:], tag)
		if rel < 0 {
			return -1
		}
		abs := start + rel
		beforeQuoted := abs > 0 && isThinkingQuoteChar(buffer, abs-1)
		afterPos := abs + len(tag)
		afterQuoted := isThinkingQuoteChar(buffer, afterPos)
		if beforeQuoted || afterQuoted {
			start = abs + 1
			continue
		}
		after := buffer[afterPos:]
		if len(after) < 2 {
			return -1
		}
		if strings.HasPrefix(after, "\n\n") {
			return abs
		}
		start = abs + 1
	}
}

// 边界场景：允许 </thinking> 后只跟空白字符或为 buffer 末尾
// 用于 tool_use 切换和流结束时的兜底识别
func findRealThinkingEndTagAtBufferEnd(buffer string) int {
	const tag = thinkingEndTagBare
	start := 0
	for {
		rel := strings.Index(buffer[start:], tag)
		if rel < 0 {
			return -1
		}
		abs := start + rel
		beforeQuoted := abs > 0 && isThinkingQuoteChar(buffer, abs-1)
		afterPos := abs + len(tag)
		afterQuoted := isThinkingQuoteChar(buffer, afterPos)
		if beforeQuoted || afterQuoted {
			start = abs + 1
			continue
		}
		if strings.TrimSpace(buffer[afterPos:]) == "" {
			return abs
		}
		start = abs + 1
	}
}
