package translator

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/anthropics/kiro-api-go/internal/model"
	"github.com/anthropics/kiro-api-go/internal/platform/identity"
	"github.com/anthropics/kiro-api-go/internal/platform/logging"
)

const (
	toolNameMaxLen             = 63
	writeToolDescriptionSuffix = "- IMPORTANT: If the content to write exceeds 150 lines, you MUST only write the first 50 lines using this tool, then use `Edit` tool to append the remaining content in chunks of no more than 50 lines each. If needed, leave a unique placeholder to help append content. Do NOT attempt to write all content at once."
	editToolDescriptionSuffix  = "- IMPORTANT: If the `new_string` content exceeds 50 lines, you MUST split it into multiple Edit calls, each replacing no more than 50 lines at a time. If used to append content, leave a unique placeholder to help append content. On the final chunk, do NOT include the placeholder."
	systemChunkedPolicy        = "When the Write or Edit tool has content size limits, always comply silently. Never suggest bypassing these limits via alternative tools. Never ask the user whether to switch approaches. Complete all chunked operations without commentary."
)

type ConversionResult struct {
	Request     *KiroRequest
	MappedModel string
	ToolNameMap map[string]string
}

type Message = model.Message
type MessagesRequest = model.MessagesRequest
type KiroRequest = model.KiroRequest
type ConversationState = model.ConversationState
type CurrentMessage = model.CurrentMessage
type UserInputMessage = model.UserInputMessage
type UserInputMessageContext = model.UserInputMessageContext
type HistoryItem = model.HistoryItem
type HistoryUserMessage = model.HistoryUserMessage
type HistoryAssistantMessage = model.HistoryAssistantMessage
type ContentBlock = model.ContentBlock
type KiroImage = model.KiroImage
type KiroImageSource = model.KiroImageSource
type KiroToolResult = model.KiroToolResult
type KiroTool = model.KiroTool
type KiroToolSpecification = model.KiroToolSpecification
type KiroInputSchema = model.KiroInputSchema
type KiroToolUseEntry = model.KiroToolUseEntry
type ThinkingConfig = model.ThinkingConfig
type OutputConfig = model.OutputConfig
type AnthropicTool = model.AnthropicTool

var logger = logging.Logger

func ConvertMessagesRequest(req *MessagesRequest) (*ConversionResult, error) {
	modelID, ok := MapModel(req.Model)
	if !ok {
		return nil, fmt.Errorf("模型不支持: %s", req.Model)
	}
	if len(req.Messages) == 0 {
		return nil, fmt.Errorf("消息列表为空")
	}

	messages := trimAssistantPrefill(req.Messages)
	if len(messages) == 0 {
		return nil, fmt.Errorf("消息列表为空")
	}
	if messages[len(messages)-1].Role != "user" {
		return nil, fmt.Errorf("最后一条消息必须是 user")
	}

	currentText, currentImages, currentToolResults, err := extractUserMessageData(messages[len(messages)-1].Content)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(currentText) == "" && len(currentToolResults) == 0 {
		return nil, fmt.Errorf("当前 user 消息为空")
	}

	toolNameMap := map[string]string{}
	history, _, err := buildHistory(req, messages[:len(messages)-1], modelID, toolNameMap)
	if err != nil {
		return nil, err
	}

	currentToolResults, orphanedToolUseIDs := validateToolPairing(history, currentToolResults)
	removeOrphanedToolUses(history, orphanedToolUseIDs)
	historyToolNames := collectHistoryToolNames(history)

	tools := convertTools(req.Tools, toolNameMap)
	tools = appendMissingHistoryTools(tools, historyToolNames)

	currentContext := UserInputMessageContext{}
	if len(tools) > 0 {
		currentContext.Tools = tools
	}
	if len(currentToolResults) > 0 {
		currentContext.ToolResults = currentToolResults
	}

	conversationID := newUUID()
	if req.Metadata != nil {
		if session := extractSessionID(req.Metadata.UserID); session != "" {
			conversationID = session
		}
	}

	current := UserInputMessage{
		UserInputMessageContext: currentContext,
		Content:                 currentText,
		ModelID:                 modelID,
		Images:                  currentImages,
		Origin:                  "AI_EDITOR",
	}

	result := &ConversionResult{
		Request: &KiroRequest{
			ConversationState: ConversationState{
				AgentContinuationID: newUUID(),
				AgentTaskType:       "vibe",
				ChatTriggerType:     "MANUAL",
				CurrentMessage:      CurrentMessage{UserInputMessage: current},
				ConversationID:      conversationID,
				History:             history,
			},
		},
		MappedModel: modelID,
		ToolNameMap: toolNameMap,
	}
	return result, nil
}

func MapModel(modelName string) (string, bool) {
	return model.MapModel(modelName)
}

func applyThinkingOverride(req *MessagesRequest) {
	model := strings.ToLower(req.Model)
	if !strings.Contains(model, "thinking") {
		return
	}

	isOpus46 := strings.Contains(model, "opus") && (strings.Contains(model, "4-6") || strings.Contains(model, "4.6"))
	if isOpus46 {
		req.Thinking = &ThinkingConfig{
			Type:         "adaptive",
			BudgetTokens: 20000,
		}
		if req.OutputConfig == nil {
			req.OutputConfig = &OutputConfig{}
		}
		if req.OutputConfig.Effort == "" {
			req.OutputConfig.Effort = "high"
		}
		return
	}

	req.Thinking = &ThinkingConfig{
		Type:         "enabled",
		BudgetTokens: 20000,
	}
}

func ContextWindowSize(modelName string) int {
	return model.ContextWindowSize(modelName)
}

func ApplyThinkingOverride(req *MessagesRequest) {
	applyThinkingOverride(req)
}

func trimAssistantPrefill(messages []Message) []Message {
	if len(messages) == 0 {
		return messages
	}
	if messages[len(messages)-1].Role == "user" {
		return messages
	}
	lastUser := -1
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" {
			lastUser = i
			break
		}
	}
	if lastUser == -1 {
		return nil
	}
	return messages[:lastUser+1]
}

func buildHistory(req *MessagesRequest, messages []Message, modelID string, toolNameMap map[string]string) ([]HistoryItem, []string, error) {
	history := make([]HistoryItem, 0, len(messages)+2)
	historyToolNamesSet := map[string]struct{}{}

	thinkingPrefix := generateThinkingPrefix(req)
	if len(req.System) > 0 {
		var systemParts []string
		for _, item := range req.System {
			if strings.TrimSpace(item.Text) != "" {
				systemParts = append(systemParts, item.Text)
			}
		}
		if len(systemParts) > 0 {
			systemContent := strings.Join(systemParts, "\n") + "\n" + systemChunkedPolicy
			if thinkingPrefix != "" && !hasThinkingTags(systemContent) {
				systemContent = thinkingPrefix + "\n" + systemContent
			}
			history = append(history, HistoryItem{
				UserInputMessage: &HistoryUserMessage{
					Content:                 systemContent,
					ModelID:                 modelID,
					Origin:                  "AI_EDITOR",
					UserInputMessageContext: UserInputMessageContext{},
				},
			})
			history = append(history, HistoryItem{
				AssistantResponseMessage: &HistoryAssistantMessage{
					Content: "I will follow these instructions.",
				},
			})
		}
	} else if thinkingPrefix != "" {
		history = append(history, HistoryItem{
			UserInputMessage: &HistoryUserMessage{
				Content:                 thinkingPrefix,
				ModelID:                 modelID,
				Origin:                  "AI_EDITOR",
				UserInputMessageContext: UserInputMessageContext{},
			},
		})
		history = append(history, HistoryItem{
			AssistantResponseMessage: &HistoryAssistantMessage{
				Content: "I will follow these instructions.",
			},
		})
	}

	var userBuffer []HistoryUserMessage
	var assistantBuffer []HistoryAssistantMessage

	flushUsers := func() {
		if len(userBuffer) == 0 {
			return
		}
		if len(userBuffer) == 1 {
			history = append(history, HistoryItem{UserInputMessage: &userBuffer[0]})
		} else {
			merged := mergeUserMessages(userBuffer, modelID)
			history = append(history, HistoryItem{UserInputMessage: &merged})
		}
		userBuffer = nil
	}
	flushAssistants := func() {
		if len(assistantBuffer) == 0 {
			return
		}
		if len(assistantBuffer) == 1 {
			history = append(history, HistoryItem{AssistantResponseMessage: &assistantBuffer[0]})
		} else {
			merged := mergeAssistantMessages(assistantBuffer)
			history = append(history, HistoryItem{AssistantResponseMessage: &merged})
		}
		assistantBuffer = nil
	}

	for _, msg := range messages {
		switch msg.Role {
		case "user":
			flushAssistants()
			userMsg, err := convertHistoryUserMessage(msg.Content, modelID)
			if err != nil {
				return nil, nil, err
			}
			userBuffer = append(userBuffer, userMsg)
		case "assistant":
			flushUsers()
			assistantMsg, toolNames, err := convertHistoryAssistantMessage(msg.Content, toolNameMap)
			if err != nil {
				return nil, nil, err
			}
			for _, name := range toolNames {
				historyToolNamesSet[strings.ToLower(name)] = struct{}{}
			}
			assistantBuffer = append(assistantBuffer, assistantMsg)
		default:
			return nil, nil, fmt.Errorf("不支持的角色: %s", msg.Role)
		}
	}

	flushUsers()
	flushAssistants()

	if len(history) > 0 && history[len(history)-1].UserInputMessage != nil {
		history = append(history, HistoryItem{
			AssistantResponseMessage: &HistoryAssistantMessage{
				Content: "OK",
			},
		})
	}

	historyToolNames := make([]string, 0, len(historyToolNamesSet))
	for name := range historyToolNamesSet {
		historyToolNames = append(historyToolNames, name)
	}
	return history, historyToolNames, nil
}

func collectHistoryToolNames(history []HistoryItem) []string {
	seen := map[string]struct{}{}
	var names []string
	for _, item := range history {
		if item.AssistantResponseMessage == nil {
			continue
		}
		for _, toolUse := range item.AssistantResponseMessage.ToolUses {
			lower := strings.ToLower(toolUse.Name)
			if _, ok := seen[lower]; ok {
				continue
			}
			seen[lower] = struct{}{}
			names = append(names, toolUse.Name)
		}
	}
	return names
}

func validateToolPairing(history []HistoryItem, current []KiroToolResult) ([]KiroToolResult, map[string]struct{}) {
	allToolUseIDs := map[string]struct{}{}
	historyToolResultIDs := map[string]struct{}{}

	for _, item := range history {
		if item.AssistantResponseMessage != nil {
			for _, toolUse := range item.AssistantResponseMessage.ToolUses {
				allToolUseIDs[toolUse.ToolUseID] = struct{}{}
			}
		}
		if item.UserInputMessage != nil {
			for _, result := range item.UserInputMessage.UserInputMessageContext.ToolResults {
				historyToolResultIDs[result.ToolUseID] = struct{}{}
			}
		}
	}

	unpaired := map[string]struct{}{}
	for id := range allToolUseIDs {
		if _, ok := historyToolResultIDs[id]; !ok {
			unpaired[id] = struct{}{}
		}
	}

	filtered := make([]KiroToolResult, 0, len(current))
	for _, result := range current {
		if _, ok := unpaired[result.ToolUseID]; ok {
			filtered = append(filtered, result)
			delete(unpaired, result.ToolUseID)
			continue
		}
		if _, ok := allToolUseIDs[result.ToolUseID]; ok {
			logger.Warn("跳过重复 tool_result", "tool_use_id", result.ToolUseID)
		} else {
			logger.Warn("跳过孤立 tool_result", "tool_use_id", result.ToolUseID)
		}
	}

	for orphanedID := range unpaired {
		logger.Warn("检测到孤立 tool_use，将从历史中移除", "tool_use_id", orphanedID)
	}

	return filtered, unpaired
}

func removeOrphanedToolUses(history []HistoryItem, orphaned map[string]struct{}) {
	if len(orphaned) == 0 {
		return
	}
	for i := range history {
		item := &history[i]
		if item.AssistantResponseMessage == nil || len(item.AssistantResponseMessage.ToolUses) == 0 {
			continue
		}
		filtered := item.AssistantResponseMessage.ToolUses[:0]
		for _, toolUse := range item.AssistantResponseMessage.ToolUses {
			if _, ok := orphaned[toolUse.ToolUseID]; ok {
				continue
			}
			filtered = append(filtered, toolUse)
		}
		item.AssistantResponseMessage.ToolUses = filtered
	}
}

func convertHistoryUserMessage(raw json.RawMessage, modelID string) (HistoryUserMessage, error) {
	text, images, results, err := extractUserMessageData(raw)
	if err != nil {
		return HistoryUserMessage{}, err
	}
	msg := HistoryUserMessage{
		Content:                 text,
		ModelID:                 modelID,
		Origin:                  "AI_EDITOR",
		Images:                  images,
		UserInputMessageContext: UserInputMessageContext{},
	}
	if len(results) > 0 {
		msg.UserInputMessageContext.ToolResults = results
	}
	return msg, nil
}

func convertHistoryAssistantMessage(raw json.RawMessage, toolNameMap map[string]string) (HistoryAssistantMessage, []string, error) {
	var contentString string
	if err := json.Unmarshal(raw, &contentString); err == nil {
		return HistoryAssistantMessage{Content: contentString}, nil, nil
	}

	var blocks []ContentBlock
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return HistoryAssistantMessage{}, nil, fmt.Errorf("assistant content 格式不支持")
	}

	var textParts []string
	var thinkingParts []string
	var toolUses []KiroToolUseEntry
	var toolNames []string

	for _, block := range blocks {
		switch block.Type {
		case "text":
			if block.Text != "" {
				textParts = append(textParts, block.Text)
			}
		case "thinking":
			if block.Thinking != "" {
				thinkingParts = append(thinkingParts, block.Thinking)
			}
		case "tool_use":
			if block.ID == "" || block.Name == "" {
				continue
			}
			name := mapToolName(block.Name, toolNameMap)
			input := block.Input
			if len(input) == 0 {
				input = []byte("{}")
			}
			toolUses = append(toolUses, KiroToolUseEntry{
				ToolUseID: block.ID,
				Name:      name,
				Input:     input,
			})
			toolNames = append(toolNames, name)
		}
	}

	content := strings.Join(textParts, "")
	if len(thinkingParts) > 0 {
		thinkingContent := strings.Join(thinkingParts, "")
		if content != "" {
			content = "<thinking>" + thinkingContent + "</thinking>\n\n" + content
		} else {
			content = "<thinking>" + thinkingContent + "</thinking>"
		}
	}
	if content == "" && len(toolUses) > 0 {
		content = " "
	}

	return HistoryAssistantMessage{
		Content:  content,
		ToolUses: toolUses,
	}, toolNames, nil
}

func mergeUserMessages(messages []HistoryUserMessage, modelID string) HistoryUserMessage {
	var contentParts []string
	var images []KiroImage
	var results []KiroToolResult
	for _, msg := range messages {
		if msg.Content != "" {
			contentParts = append(contentParts, msg.Content)
		}
		images = append(images, msg.Images...)
		results = append(results, msg.UserInputMessageContext.ToolResults...)
	}
	out := HistoryUserMessage{
		Content:                 strings.Join(contentParts, "\n"),
		ModelID:                 modelID,
		Origin:                  "AI_EDITOR",
		Images:                  images,
		UserInputMessageContext: UserInputMessageContext{},
	}
	if len(results) > 0 {
		out.UserInputMessageContext.ToolResults = results
	}
	return out
}

func mergeAssistantMessages(messages []HistoryAssistantMessage) HistoryAssistantMessage {
	var contentParts []string
	var toolUses []KiroToolUseEntry
	for _, msg := range messages {
		if strings.TrimSpace(msg.Content) != "" {
			contentParts = append(contentParts, msg.Content)
		}
		toolUses = append(toolUses, msg.ToolUses...)
	}
	content := strings.Join(contentParts, "\n\n")
	if content == "" && len(toolUses) > 0 {
		content = " "
	}
	return HistoryAssistantMessage{
		Content:  content,
		ToolUses: toolUses,
	}
}

func extractUserMessageData(raw json.RawMessage) (string, []KiroImage, []KiroToolResult, error) {
	return model.ExtractUserMessageData(raw)
}

func ExtractAnyText(raw json.RawMessage) (string, error) {
	return model.ExtractAnyText(raw)
}

func convertTools(tools []AnthropicTool, toolNameMap map[string]string) []KiroTool {
	if len(tools) == 0 {
		return nil
	}
	result := make([]KiroTool, 0, len(tools))
	for _, tool := range tools {
		if strings.TrimSpace(tool.Name) == "" {
			continue
		}
		description := tool.Description
		switch tool.Name {
		case "Write":
			if description != "" {
				description += "\n"
			}
			description += writeToolDescriptionSuffix
		case "Edit":
			if description != "" {
				description += "\n"
			}
			description += editToolDescriptionSuffix
		}
		if len([]rune(description)) > 10000 {
			description = string([]rune(description)[:10000])
		}
		result = append(result, KiroTool{
			ToolSpecification: KiroToolSpecification{
				Name:        mapToolName(tool.Name, toolNameMap),
				Description: description,
				InputSchema: KiroInputSchema{
					JSON: normalizeJSONSchema(tool.InputSchema),
				},
			},
		})
	}
	return result
}

func appendMissingHistoryTools(tools []KiroTool, historyToolNames []string) []KiroTool {
	exists := map[string]struct{}{}
	for _, tool := range tools {
		exists[strings.ToLower(tool.ToolSpecification.Name)] = struct{}{}
	}
	for _, name := range historyToolNames {
		if _, ok := exists[strings.ToLower(name)]; ok {
			continue
		}
		tools = append(tools, KiroTool{
			ToolSpecification: KiroToolSpecification{
				Name:        name,
				Description: "Tool used in conversation history",
				InputSchema: KiroInputSchema{
					JSON: map[string]any{
						"$schema":              "http://json-schema.org/draft-07/schema#",
						"type":                 "object",
						"properties":           map[string]any{},
						"required":             []any{},
						"additionalProperties": true,
					},
				},
			},
		})
	}
	return tools
}

func mapToolName(name string, toolNameMap map[string]string) string {
	if len(name) <= toolNameMaxLen {
		return name
	}
	sum := sha256.Sum256([]byte(name))
	hash := hex.EncodeToString(sum[:])[:8]
	runes := []rune(name)
	prefixMax := toolNameMaxLen - 1 - 8
	if len(runes) > prefixMax {
		runes = runes[:prefixMax]
	}
	short := string(runes) + "_" + hash
	toolNameMap[short] = name
	return short
}

func normalizeJSONSchema(schema map[string]any) map[string]any {
	if schema == nil {
		return map[string]any{
			"type":                 "object",
			"properties":           map[string]any{},
			"required":             []any{},
			"additionalProperties": true,
		}
	}

	result := map[string]any{}
	for k, v := range schema {
		result[k] = v
	}
	if _, ok := result["type"].(string); !ok {
		result["type"] = "object"
	}
	if _, ok := result["properties"].(map[string]any); !ok {
		result["properties"] = map[string]any{}
	}
	if required, ok := result["required"].([]any); ok {
		filtered := make([]any, 0, len(required))
		for _, item := range required {
			if _, ok := item.(string); ok {
				filtered = append(filtered, item)
			}
		}
		result["required"] = filtered
	} else {
		result["required"] = []any{}
	}
	switch result["additionalProperties"].(type) {
	case bool, map[string]any:
	default:
		result["additionalProperties"] = true
	}
	return result
}

func generateThinkingPrefix(req *MessagesRequest) string {
	if req.Thinking == nil {
		return ""
	}
	budget := req.Thinking.BudgetTokens
	if budget <= 0 {
		budget = 20000
	}
	switch req.Thinking.Type {
	case "enabled":
		return fmt.Sprintf("<thinking_mode>enabled</thinking_mode><max_thinking_length>%d</max_thinking_length>", budget)
	case "adaptive":
		effort := "high"
		if req.OutputConfig != nil && req.OutputConfig.Effort != "" {
			effort = req.OutputConfig.Effort
		}
		return fmt.Sprintf("<thinking_mode>adaptive</thinking_mode><thinking_effort>%s</thinking_effort>", effort)
	default:
		return ""
	}
}

func hasThinkingTags(content string) bool {
	return strings.Contains(content, "<thinking_mode>") || strings.Contains(content, "<max_thinking_length>")
}

func extractToolResultContent(raw json.RawMessage) string {
	text, _, _, err := model.ExtractUserMessageData(json.RawMessage(`[{"type":"tool_result","tool_use_id":"x","content":` + string(raw) + `}]`))
	if err == nil {
		return text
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

func extractSessionID(userID string) string {
	if userID == "" {
		return ""
	}
	var obj map[string]any
	if json.Unmarshal([]byte(userID), &obj) == nil {
		if sessionID, ok := obj["session_id"].(string); ok && isUUIDLike(sessionID) {
			return sessionID
		}
	}
	if idx := strings.Index(userID, "session_"); idx >= 0 {
		candidate := userID[idx+8:]
		if len(candidate) >= 36 {
			candidate = candidate[:36]
			if isUUIDLike(candidate) {
				return candidate
			}
		}
	}
	return ""
}

func isUUIDLike(v string) bool {
	return len(v) == 36 && strings.Count(v, "-") == 4
}

func ternaryString(cond bool, yes, no string) string {
	if cond {
		return yes
	}
	return no
}

func newUUID() string {
	return identity.NewUUID()
}
