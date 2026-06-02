package model

import (
	"encoding/json"
	"fmt"
	"strings"
)

type ErrorResponse struct {
	Error ErrorDetail `json:"error"`
}

type ErrorDetail struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

type Message struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

type SystemMessage struct {
	Text         string        `json:"text"`
	CacheControl *CacheControl `json:"cache_control,omitempty"`
}

type SystemMessages []SystemMessage

func (s *SystemMessages) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*s = nil
		return nil
	}

	var rawString string
	if err := json.Unmarshal(data, &rawString); err == nil {
		*s = SystemMessages{{Text: rawString}}
		return nil
	}

	var arr []SystemMessage
	if err := json.Unmarshal(data, &arr); err != nil {
		return fmt.Errorf("system 字段格式不支持")
	}
	*s = SystemMessages(arr)
	return nil
}

type MessagesRequest struct {
	Model        string           `json:"model"`
	MaxTokens    int              `json:"max_tokens"`
	Messages     []Message        `json:"messages"`
	Stream       bool             `json:"stream"`
	System       SystemMessages   `json:"system"`
	Tools        []AnthropicTool  `json:"tools,omitempty"`
	ToolChoice   json.RawMessage  `json:"tool_choice,omitempty"`
	Thinking     *ThinkingConfig  `json:"thinking,omitempty"`
	OutputConfig *OutputConfig    `json:"output_config,omitempty"`
	Metadata     *RequestMetadata `json:"metadata,omitempty"`
}

type CountTokensRequest struct {
	Model    string          `json:"model"`
	Messages []Message       `json:"messages"`
	System   SystemMessages  `json:"system"`
	Tools    []AnthropicTool `json:"tools,omitempty"`
}

type CountTokensResponse struct {
	InputTokens int `json:"input_tokens"`
}

type ContentBlock struct {
	Type         string          `json:"type"`
	Text         string          `json:"text,omitempty"`
	Thinking     string          `json:"thinking,omitempty"`
	Content      json.RawMessage `json:"content,omitempty"`
	ToolUseID    string          `json:"tool_use_id,omitempty"`
	Name         string          `json:"name,omitempty"`
	Input        json.RawMessage `json:"input,omitempty"`
	ID           string          `json:"id,omitempty"`
	IsError      *bool           `json:"is_error,omitempty"`
	Source       *ImageSource    `json:"source,omitempty"`
	CacheControl *CacheControl   `json:"cache_control,omitempty"`
}

// CacheControl 对应 Anthropic 协议中的 cache_control 断点。
// 出现在 system / tools / content block 上，标记一个提示词缓存前缀段。
type CacheControl struct {
	Type string `json:"type"`
	TTL  string `json:"ttl,omitempty"`
}

type KiroRequest struct {
	ConversationState ConversationState `json:"conversationState"`
	ProfileARN        string            `json:"profileArn,omitempty"`
}

type ConversationState struct {
	AgentContinuationID string         `json:"agentContinuationId,omitempty"`
	AgentTaskType       string         `json:"agentTaskType,omitempty"`
	ChatTriggerType     string         `json:"chatTriggerType,omitempty"`
	CurrentMessage      CurrentMessage `json:"currentMessage"`
	ConversationID      string         `json:"conversationId"`
	History             []HistoryItem  `json:"history,omitempty"`
}

type CurrentMessage struct {
	UserInputMessage UserInputMessage `json:"userInputMessage"`
}

type UserInputMessage struct {
	UserInputMessageContext UserInputMessageContext `json:"userInputMessageContext"`
	Content                 string                  `json:"content"`
	ModelID                 string                  `json:"modelId"`
	Images                  []KiroImage             `json:"images,omitempty"`
	Origin                  string                  `json:"origin,omitempty"`
}

type UserInputMessageContext struct {
	ToolResults []KiroToolResult `json:"toolResults,omitempty"`
	Tools       []KiroTool       `json:"tools,omitempty"`
}

type HistoryItem struct {
	UserInputMessage         *HistoryUserMessage      `json:"userInputMessage,omitempty"`
	AssistantResponseMessage *HistoryAssistantMessage `json:"assistantResponseMessage,omitempty"`
}

type HistoryUserMessage struct {
	Content                 string                  `json:"content"`
	ModelID                 string                  `json:"modelId"`
	Origin                  string                  `json:"origin,omitempty"`
	Images                  []KiroImage             `json:"images,omitempty"`
	UserInputMessageContext UserInputMessageContext `json:"userInputMessageContext,omitempty"`
}

type HistoryAssistantMessage struct {
	Content  string             `json:"content"`
	ToolUses []KiroToolUseEntry `json:"toolUses,omitempty"`
}

type AnthropicResponse struct {
	ID           string         `json:"id"`
	Type         string         `json:"type"`
	Role         string         `json:"role"`
	Content      []ResponsePart `json:"content"`
	Model        string         `json:"model"`
	StopReason   string         `json:"stop_reason"`
	StopSequence any            `json:"stop_sequence"`
	Usage        Usage          `json:"usage"`
}

type ResponsePart struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Thinking string `json:"thinking,omitempty"`
	Name     string `json:"name,omitempty"`
	ID       string `json:"id,omitempty"`
	Input    any    `json:"input,omitempty"`
}

type Usage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
}

type RequestMetadata struct {
	UserID string `json:"user_id,omitempty"`
}

type ThinkingConfig struct {
	Type         string `json:"type"`
	BudgetTokens int    `json:"budget_tokens,omitempty"`
}

func (t *ThinkingConfig) IsEnabled() bool {
	if t == nil {
		return false
	}
	return t.Type == "enabled" || t.Type == "adaptive"
}

type OutputConfig struct {
	Effort string `json:"effort,omitempty"`
}

type AnthropicTool struct {
	Type         string         `json:"type,omitempty"`
	Name         string         `json:"name,omitempty"`
	Description  string         `json:"description,omitempty"`
	InputSchema  map[string]any `json:"input_schema,omitempty"`
	MaxUses      int            `json:"max_uses,omitempty"`
	CacheControl *CacheControl  `json:"cache_control,omitempty"`
	Raw          map[string]any `json:"-"`
}

type ImageSource struct {
	Type      string `json:"type,omitempty"`
	MediaType string `json:"media_type,omitempty"`
	Data      string `json:"data,omitempty"`
}

type KiroImage struct {
	Format string          `json:"format"`
	Source KiroImageSource `json:"source"`
}

type KiroImageSource struct {
	Bytes string `json:"bytes"`
}

type KiroTool struct {
	ToolSpecification KiroToolSpecification `json:"toolSpecification"`
}

type KiroToolSpecification struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema KiroInputSchema `json:"inputSchema"`
}

type KiroInputSchema struct {
	JSON map[string]any `json:"json"`
}

type KiroToolResult struct {
	ToolUseID string           `json:"toolUseId"`
	Content   []map[string]any `json:"content"`
	Status    string           `json:"status,omitempty"`
	IsError   bool             `json:"isError,omitempty"`
}

type KiroToolUseEntry struct {
	ToolUseID string          `json:"toolUseId"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
}

type modelVersionSpec struct {
	Aliases []string
	Target  string
}

type modelFamilySpec struct {
	Aliases       []string
	Versions      []modelVersionSpec
	DefaultTarget string
}

// modelFamilySpecs 定义模型识别规则。
// 规则会先把模型名中的 "-", ".", "_" 等分隔符移除，再按家族关键字和版本号匹配。
// 后续新增模型时，优先在这里补 family/version 配置，而不是继续堆 if/switch。
var modelFamilySpecs = []modelFamilySpec{
	{
		Aliases: []string{"sonnet"},
		Versions: []modelVersionSpec{
			{Aliases: []string{"48"}, Target: "claude-sonnet-4.8"},
			{Aliases: []string{"46"}, Target: "claude-sonnet-4.6"},
			{Aliases: []string{"45"}, Target: "claude-sonnet-4.5"},
		},
		DefaultTarget: "claude-sonnet-4.5",
	},
	{
		Aliases: []string{"opus"},
		Versions: []modelVersionSpec{
			{Aliases: []string{"48"}, Target: "claude-opus-4.8"},
			{Aliases: []string{"47"}, Target: "claude-opus-4.7"},
			{Aliases: []string{"45"}, Target: "claude-opus-4.5"},
			{Aliases: []string{"46"}, Target: "claude-opus-4.6"},
		},
		DefaultTarget: "claude-opus-4.6",
	},
	{
		Aliases: []string{"haiku", "kaiku"},
		Versions: []modelVersionSpec{
			{Aliases: []string{"45"}, Target: "claude-haiku-4.5"},
		},
		DefaultTarget: "claude-haiku-4.5",
	},
}

func MapModel(name string) (string, bool) {
	name = normalizeModelName(name)
	if name == "" {
		return "", false
	}
	for _, family := range modelFamilySpecs {
		if !containsAny(name, family.Aliases) {
			continue
		}
		for _, version := range family.Versions {
			if containsAny(name, version.Aliases) {
				return version.Target, true
			}
		}
		if family.DefaultTarget != "" {
			return family.DefaultTarget, true
		}
		return "", false
	}
	return "", false
}

func normalizeModelName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	b.Grow(len(name))
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func containsAny(s string, needles []string) bool {
	for _, needle := range needles {
		if needle != "" && strings.Contains(s, needle) {
			return true
		}
	}
	return false
}

// SupportedModel 描述 /v1/models 暴露给客户端的一个模型条目
type SupportedModel struct {
	ID          string
	DisplayName string
	Created     int64
	MaxTokens   int
}

// supportedModels 是目前服务端对外声明支持的模型清单。
// 拓展方式：向此切片追加新的 SupportedModel，并确保 MapModel 能正确解析其 ID。
// 带 "-thinking" 后缀的变种无需额外映射：translator.applyThinkingOverride 基于后缀自动启用 thinking。
var supportedModels = []SupportedModel{
	{ID: "claude-opus-4-8", DisplayName: "Claude Opus 4.8", Created: 1779897600, MaxTokens: 64000},
	{ID: "claude-opus-4-8-thinking", DisplayName: "Claude Opus 4.8 (Thinking)", Created: 1779897600, MaxTokens: 64000},
	{ID: "claude-sonnet-4-8", DisplayName: "Claude Sonnet 4.8", Created: 1779897600, MaxTokens: 64000},
	{ID: "claude-sonnet-4-8-thinking", DisplayName: "Claude Sonnet 4.8 (Thinking)", Created: 1779897600, MaxTokens: 64000},
	{ID: "claude-opus-4-7", DisplayName: "Claude Opus 4.7", Created: 1776276000, MaxTokens: 64000},
	{ID: "claude-opus-4-7-thinking", DisplayName: "Claude Opus 4.7 (Thinking)", Created: 1776276000, MaxTokens: 64000},
	{ID: "claude-opus-4-6", DisplayName: "Claude Opus 4.6", Created: 1770163200, MaxTokens: 64000},
	{ID: "claude-opus-4-6-thinking", DisplayName: "Claude Opus 4.6 (Thinking)", Created: 1770163200, MaxTokens: 64000},
	{ID: "claude-sonnet-4-6", DisplayName: "Claude Sonnet 4.6", Created: 1771286400, MaxTokens: 64000},
	{ID: "claude-sonnet-4-6-thinking", DisplayName: "Claude Sonnet 4.6 (Thinking)", Created: 1771286400, MaxTokens: 64000},
	{ID: "claude-opus-4-5-20251101", DisplayName: "Claude Opus 4.5", Created: 1763942400, MaxTokens: 64000},
	{ID: "claude-opus-4-5-20251101-thinking", DisplayName: "Claude Opus 4.5 (Thinking)", Created: 1763942400, MaxTokens: 64000},
	{ID: "claude-sonnet-4-5-20250929", DisplayName: "Claude Sonnet 4.5", Created: 1759104000, MaxTokens: 64000},
	{ID: "claude-sonnet-4-5-20250929-thinking", DisplayName: "Claude Sonnet 4.5 (Thinking)", Created: 1759104000, MaxTokens: 64000},
	{ID: "claude-haiku-4-5-20251001", DisplayName: "Claude Haiku 4.5", Created: 1759276800, MaxTokens: 64000},
	{ID: "claude-haiku-4-5-20251001-thinking", DisplayName: "Claude Haiku 4.5 (Thinking)", Created: 1759276800, MaxTokens: 64000},
}

// supportedModelAliases 暴露给客户端的短模型名别名。
// 这些别名和官方全名指向同一能力，目的是让调用方无需记忆日期后缀。
var supportedModelAliases = []SupportedModel{
	{ID: "claude-sonnet-4-5", DisplayName: "Claude Sonnet 4.5", Created: 1727568000, MaxTokens: 64000},
	{ID: "sonnet-4.5", DisplayName: "Claude Sonnet 4.5", Created: 1727568000, MaxTokens: 64000},
	{ID: "sonnet4.5", DisplayName: "Claude Sonnet 4.5", Created: 1727568000, MaxTokens: 64000},
	{ID: "sonnet-4-5", DisplayName: "Claude Sonnet 4.5", Created: 1727568000, MaxTokens: 64000},
	{ID: "claude-haiku-4-5", DisplayName: "Claude Haiku 4.5", Created: 1759276800, MaxTokens: 64000},
	{ID: "haiku-4.5", DisplayName: "Claude Haiku 4.5", Created: 1759276800, MaxTokens: 64000},
	{ID: "haiku4.5", DisplayName: "Claude Haiku 4.5", Created: 1759276800, MaxTokens: 64000},
	{ID: "haiku-4-5", DisplayName: "Claude Haiku 4.5", Created: 1759276800, MaxTokens: 64000},
}

// SupportedModels 返回当前服务端声明支持的模型清单副本
func SupportedModels() []SupportedModel {
	out := make([]SupportedModel, 0, len(supportedModels)+len(supportedModelAliases))
	out = append(out, supportedModels...)
	out = append(out, supportedModelAliases...)
	return out
}

func ContextWindowSize(name string) int {
	mapped, ok := MapModel(name)
	if !ok {
		return 200000
	}
	switch mapped {
	case "claude-sonnet-4.6", "claude-sonnet-4.8",
		"claude-opus-4.6", "claude-opus-4.7", "claude-opus-4.8":
		return 1000000
	}
	return 200000
}

func ExtractUserMessageData(raw json.RawMessage) (string, []KiroImage, []KiroToolResult, error) {
	var asString string
	if err := json.Unmarshal(raw, &asString); err == nil {
		return asString, nil, nil, nil
	}

	var blocks []ContentBlock
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return "", nil, nil, fmt.Errorf("消息 content 格式不支持")
	}

	var textParts []string
	var images []KiroImage
	var results []KiroToolResult
	for _, block := range blocks {
		switch block.Type {
		case "text":
			if strings.TrimSpace(block.Text) != "" {
				textParts = append(textParts, block.Text)
			}
		case "thinking":
			if strings.TrimSpace(block.Thinking) != "" {
				textParts = append(textParts, block.Thinking)
			}
		case "image":
			if block.Source != nil {
				if format := mediaTypeToFormat(block.Source.MediaType); format != "" {
					images = append(images, KiroImage{
						Format: format,
						Source: KiroImageSource{Bytes: block.Source.Data},
					})
				}
			}
		case "tool_result":
			if block.ToolUseID == "" {
				continue
			}
			resultText := extractToolResultContent(block.Content)
			isError := block.IsError != nil && *block.IsError
			status := "success"
			if isError {
				status = "error"
			}
			results = append(results, KiroToolResult{
				ToolUseID: block.ToolUseID,
				Content: []map[string]any{
					{"text": resultText},
				},
				Status:  status,
				IsError: isError,
			})
		case "tool_use":
			// tool_use 由 assistant 消息侧处理；这里忽略
		default:
			return "", nil, nil, fmt.Errorf("当前 Go 版本暂不支持内容块类型: %s", block.Type)
		}
	}

	return strings.Join(textParts, "\n"), images, results, nil
}

func ExtractAnyText(raw json.RawMessage) (string, error) {
	text, _, _, err := ExtractUserMessageData(raw)
	if err == nil {
		return text, nil
	}

	var asString string
	if err := json.Unmarshal(raw, &asString); err == nil {
		return asString, nil
	}

	var blocks []ContentBlock
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return "", err
	}

	var parts []string
	for _, block := range blocks {
		switch block.Type {
		case "text":
			if block.Text != "" {
				parts = append(parts, block.Text)
			}
		case "thinking":
			if block.Thinking != "" {
				parts = append(parts, block.Thinking)
			}
		case "tool_result":
			if text := extractToolResultContent(block.Content); text != "" {
				parts = append(parts, text)
			}
		}
	}
	return strings.Join(parts, "\n"), nil
}

func extractToolResultContent(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var asString string
	if json.Unmarshal(raw, &asString) == nil {
		return asString
	}
	var arr []map[string]any
	if json.Unmarshal(raw, &arr) == nil {
		var parts []string
		for _, item := range arr {
			if text, ok := item["text"].(string); ok {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, "\n")
	}
	return string(raw)
}

func mediaTypeToFormat(mediaType string) string {
	switch mediaType {
	case "image/jpeg":
		return "jpeg"
	case "image/png":
		return "png"
	case "image/gif":
		return "gif"
	case "image/webp":
		return "webp"
	default:
		return ""
	}
}
