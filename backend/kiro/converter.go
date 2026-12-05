package kiro

import (
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// AnthropicRequest 是 /v1/messages 的请求体。
type AnthropicRequest struct {
	Model        string                 `json:"model"`
	Messages     []AnthropicMessage     `json:"messages"`
	MaxTokens    int                    `json:"max_tokens"`
	Stream       bool                   `json:"stream"`
	System       string                 `json:"system"`
	Tools        []AnthropicTool        `json:"tools,omitempty"`
	ToolChoice   json.RawMessage        `json:"tool_choice,omitempty"`
	Thinking     json.RawMessage        `json:"thinking,omitempty"`
	OutputConfig *AnthropicOutputConfig `json:"output_config,omitempty"`
	OutputFormat *AnthropicOutputFormat `json:"output_format,omitempty"`
}

type AnthropicOutputConfig struct {
	Effort string                 `json:"effort,omitempty"`
	Format *AnthropicOutputFormat `json:"format,omitempty"`
}

// AnthropicOutputFormat 描述结构化输出要求（Anthropic structured outputs）。
type AnthropicOutputFormat struct {
	Type   string          `json:"type"`
	Name   string          `json:"name,omitempty"`
	Schema json.RawMessage `json:"schema,omitempty"`
}

// AnthropicMessage 的 Content 支持字符串或以文本/工具块组成的数组。
type AnthropicMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

type AnthropicContentBlock struct {
	Type         string                `json:"type"`
	Text         string                `json:"text,omitempty"`
	ID           string                `json:"id,omitempty"`
	Name         string                `json:"name,omitempty"`
	Input        json.RawMessage       `json:"input,omitempty"`
	ToolUseID    string                `json:"tool_use_id,omitempty"`
	Content      any                   `json:"content,omitempty"` // tool_result 内容：字符串或块数组
	IsError      bool                  `json:"is_error,omitempty"`
	CacheControl json.RawMessage       `json:"cache_control,omitempty"`
	Source       *AnthropicImageSource `json:"source,omitempty"`
}

// AnthropicImageSource 是 Anthropic image 块的 source 字段。
type AnthropicImageSource struct {
	Type      string `json:"type"` // base64 | url
	MediaType string `json:"media_type,omitempty"`
	Data      string `json:"data,omitempty"`
	URL       string `json:"url,omitempty"`
}

type AnthropicTool struct {
	Name         string          `json:"name"`
	Description  string          `json:"description"`
	InputSchema  json.RawMessage `json:"input_schema"`
	CacheControl json.RawMessage `json:"cache_control,omitempty"`
}

// parseMessage 解析消息内容为文本和各类型块。
func parseMessage(m AnthropicMessage) (text string, blocks []AnthropicContentBlock) {
	raw := strings.TrimSpace(string(m.Content))
	if raw == "" || raw == "null" {
		return "", nil
	}
	if strings.HasPrefix(raw, `"`) {
		var s string
		if err := json.Unmarshal(m.Content, &s); err == nil {
			return s, nil
		}
		return "", nil
	}
	_ = json.Unmarshal(m.Content, &blocks)
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" && b.Text != "" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, ""), blocks
}

// toolResultText 提取 tool_result 内容中的文本。
func toolResultText(content any) string {
	switch v := content.(type) {
	case string:
		return v
	case []interface{}:
		var sb strings.Builder
		for _, item := range v {
			if m, ok := item.(map[string]interface{}); ok {
				if t, ok := m["text"].(string); ok {
					sb.WriteString(t)
				}
			}
		}
		return sb.String()
	default:
		if content == nil {
			return ""
		}
		return fmt.Sprintf("%v", content)
	}
}

// ── Kiro 上游协议（对齐 kiro-cli 2.10.0 / kirocc 抓包结构）──

type KiroPayload struct {
	ConversationState            KiroConversationState             `json:"conversationState"`
	ProfileArn                   string                            `json:"profileArn,omitempty"`
	AdditionalModelRequestFields *KiroAdditionalModelRequestFields `json:"additionalModelRequestFields,omitempty"`
}

type KiroAdditionalModelRequestFields struct {
	OutputConfig *KiroOutputConfig `json:"output_config,omitempty"`
}

type KiroOutputConfig struct {
	Effort string `json:"effort,omitempty"`
}

type KiroConversationState struct {
	ChatTriggerType string             `json:"chatTriggerType"`
	AgentTaskType   string             `json:"agentTaskType"`
	CurrentMessage  KiroCurrentMessage `json:"currentMessage"`
	History         []KiroHistoryEntry `json:"history,omitempty"`
}

type KiroCurrentMessage struct {
	UserInputMessage KiroUserInputMessage `json:"userInputMessage"`
}

type KiroUserInputMessage struct {
	Content                 string                       `json:"content"`
	ModelID                 string                       `json:"modelId,omitempty"`
	Origin                  string                       `json:"origin"`
	Images                  []KiroImage                  `json:"images,omitempty"`
	UserInputMessageContext *KiroUserInputMessageContext `json:"userInputMessageContext,omitempty"`
	CachePoint              *KiroCachePoint              `json:"cachePoint,omitempty"`
}

// KiroImage 是 Kiro 线协议里的图片附件。
type KiroImage struct {
	Format string          `json:"format"`
	Source KiroImageSource `json:"source"`
}

type KiroImageSource struct {
	Bytes string `json:"bytes"`
}

type KiroCachePoint struct {
	Type string `json:"type"`
}

type KiroUserInputMessageContext struct {
	Tools       []KiroToolEntry  `json:"tools,omitempty"`
	ToolResults []KiroToolResult `json:"toolResults,omitempty"`
}

type KiroToolEntry struct {
	ToolSpecification *KiroToolSpecification `json:"toolSpecification,omitempty"`
	CachePoint        *KiroCachePoint        `json:"cachePoint,omitempty"`
}

type KiroToolSpecification struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema KiroInputSchema `json:"inputSchema"`
}

type KiroInputSchema struct {
	JSON json.RawMessage `json:"json"`
}

type KiroToolResult struct {
	ToolUseID string                  `json:"toolUseId"`
	Status    string                  `json:"status"`
	Content   []KiroToolResultContent `json:"content"`
}

type KiroToolResultContent struct {
	Text string                 `json:"text,omitempty"`
	JSON map[string]interface{} `json:"json,omitempty"`
}

type KiroHistoryToolUse struct {
	ToolUseID string          `json:"toolUseId"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
}

type KiroHistoryEntry struct {
	UserInputMessage         *KiroUserInputMessage         `json:"userInputMessage,omitempty"`
	AssistantResponseMessage *KiroAssistantResponseMessage `json:"assistantResponseMessage,omitempty"`
}

type KiroAssistantResponseMessage struct {
	MessageID  string               `json:"messageId,omitempty"`
	Content    string               `json:"content"`
	ToolUses   []KiroHistoryToolUse `json:"toolUses,omitempty"`
	CachePoint *KiroCachePoint      `json:"cachePoint,omitempty"`
}

const (
	originKiroCLI = "KIRO_CLI"

	// kiro-cli 在 system prompt 后会插入一条固定的 assistant 确认语
	syntheticAck = "I will fully incorporate this information when generating my responses, and explicitly acknowledge relevant parts of the summary when answering questions."

	defaultModelID = "claude-sonnet-4.6"
)

// KiroModelID 把 Anthropic 风格的模型名（claude-sonnet-4-6）
// 映射为 Kiro SKU（claude-sonnet-4.6）。
func KiroModelID(model string) string {
	m := model
	if i := strings.Index(m, "["); i > 0 {
		m = m[:i]
	}
	if m == "" {
		return defaultModelID
	}
	parts := strings.Split(m, "-")
	if n := len(parts); n >= 3 {
		last, prev := parts[n-1], parts[n-2]
		if len(last) == 1 && len(prev) == 1 && isDigit(last[0]) && isDigit(prev[0]) {
			parts[n-2] = prev + "." + last
			m = strings.Join(parts[:n-1], "-")
		}
	}
	return m
}

// AnthropicModelID 把 Kiro SKU（claude-sonnet-4.6）映射回
// Anthropic 风格（claude-sonnet-4-6）。
func AnthropicModelID(kiroID string) string {
	parts := strings.Split(kiroID, "-")
	if n := len(parts); n >= 3 {
		if dot := strings.LastIndex(parts[n-1], "."); dot > 0 && dot < len(parts[n-1])-1 {
			minor := parts[n-1][dot+1:]
			if len(minor) == 1 {
				parts = append(parts[:n-1], parts[n-1][:dot], minor)
			}
		}
	}
	return strings.Join(parts, "-")
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

// effortCapabilities 是 Kiro 上游各模型的 reasoning effort 档位。
// 不在表里的模型不发送 effort，避免上游 400。
var effortCapabilities = map[string][]string{
	"claude-opus-5":        {"low", "medium", "high", "xhigh", "max"},
	"claude-opus-4.8":      {"low", "medium", "high", "xhigh", "max"},
	"claude-opus-4.7":      {"low", "medium", "high", "xhigh", "max"},
	"claude-fable-5.1":     {"low", "medium", "high", "xhigh", "max"},
	"claude-opus-5.5":      {"low", "medium", "high", "xhigh", "max"},
	"claude-sonnet-5.5":    {"low", "medium", "high", "xhigh", "max"},
	"claude-sonnet-5":      {"low", "medium", "high", "xhigh", "max"},
	"claude-opus-4.6":      {"low", "medium", "high", "max"},
	"claude-sonnet-4.6":    {"low", "medium", "high", "max"},
	"claude-opus-4.6-1m":   {"low", "medium", "high", "max"},
	"claude-sonnet-4.6-1m": {"low", "medium", "high", "max"},
}

// resolveEffort 校验并映射 effort；4 档模型上的 xhigh 会降级为 max。
func resolveEffort(model, requested string) string {
	if requested == "" {
		return ""
	}
	levels, ok := effortCapabilities[model]
	if !ok || len(levels) == 0 {
		return ""
	}
	for _, level := range levels {
		if level == requested {
			return requested
		}
	}
	switch requested {
	case "low", "medium", "high", "xhigh", "max":
		return levels[len(levels)-1]
	}
	return ""
}

// thinkingEnabled 判断请求是否开启了思考（adaptive / enabled）。
func thinkingEnabled(raw json.RawMessage) bool {
	if len(raw) == 0 || string(raw) == "null" {
		return false
	}
	var cfg struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return false
	}
	return cfg.Type == "adaptive" || cfg.Type == "enabled"
}

// syntheticMessageID 为 assistant 历史消息生成稳定的 messageId（UUID 形式）。
func syntheticMessageID(seed string) string {
	h := sha1.Sum([]byte("assistant-msg:" + seed))
	return fmt.Sprintf("%x-%x-%x-%x-%x", h[0:4], h[4:6], h[6:8], h[8:10], h[10:16])
}

// buildToolResult 按 kiro-cli 的格式构造工具结果：
// content 是 [{json:{exit_status,stdout,stderr}}]，不是纯文本块。
func buildToolResult(id string, isError bool, text string) KiroToolResult {
	status := "success"
	exitStatus := "0"
	if isError {
		status = "error"
		exitStatus = "1"
	}
	if text == "" {
		text = "(empty result)"
	}
	return KiroToolResult{
		ToolUseID: id,
		Status:    status,
		Content: []KiroToolResultContent{{
			JSON: map[string]interface{}{
				"exit_status": exitStatus,
				"stdout":      text,
				"stderr":      "",
			},
		}},
	}
}

// unsupportedSchemaKeywords 是 Kiro API 拒绝的 JSON Schema 关键字。
var unsupportedSchemaKeywords = map[string]struct{}{
	"additionalProperties":  {},
	"$schema":               {},
	"propertyNames":         {},
	"default":               {},
	"exclusiveMinimum":      {},
	"exclusiveMaximum":      {},
	"$defs":                 {},
	"$ref":                  {},
	"patternProperties":     {},
	"if":                    {},
	"then":                  {},
	"else":                  {},
	"dependentRequired":     {},
	"dependentSchemas":      {},
	"prefixItems":           {},
	"unevaluatedProperties": {},
	"unevaluatedItems":      {},
	"contentMediaType":      {},
	"contentEncoding":       {},
	"format":                {},
	"pattern":               {},
	"minLength":             {},
	"maxLength":             {},
	"minimum":               {},
	"maximum":               {},
	"minItems":              {},
	"maxItems":              {},
	"uniqueItems":           {},
	"multipleOf":            {},
	"not":                   {},
}

// sanitizeSchema 递归移除 Kiro 不支持的 JSON Schema 关键字。
func sanitizeSchema(schema map[string]interface{}) map[string]interface{} {
	if schema == nil {
		return map[string]interface{}{}
	}
	result := make(map[string]interface{}, len(schema))
	for key, value := range schema {
		if _, drop := unsupportedSchemaKeywords[key]; drop {
			continue
		}
		switch key {
		case "const":
			result["enum"] = []interface{}{value}
		case "required":
			if arr, ok := value.([]interface{}); ok && len(arr) == 0 {
				continue
			}
			result[key] = value
		default:
			switch v := value.(type) {
			case map[string]interface{}:
				result[key] = sanitizeSchema(v)
			case []interface{}:
				sanitized := make([]interface{}, len(v))
				for i, item := range v {
					if m, ok := item.(map[string]interface{}); ok {
						sanitized[i] = sanitizeSchema(m)
					} else {
						sanitized[i] = item
					}
				}
				result[key] = sanitized
			default:
				result[key] = value
			}
		}
	}
	return result
}

// convertTools 把 Anthropic 工具定义转成 Kiro toolSpecification 列表。
// 带 cache_control 的工具后插入 cachePoint；客户端未显式标注时，
// 在工具列表末尾补一个缓存点，尽量让工具前缀命中缓存。
func convertTools(tools []AnthropicTool) []KiroToolEntry {
	if len(tools) == 0 {
		return nil
	}
	entries := make([]KiroToolEntry, 0, len(tools)+1)
	cachePoints := 0
	for _, t := range tools {
		if t.Name == "" {
			continue
		}
		desc := t.Description
		if desc == "" {
			desc = "Tool: " + t.Name
		}
		schema := t.InputSchema
		if len(schema) == 0 || string(schema) == "null" {
			schema = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		var schemaMap map[string]interface{}
		if err := json.Unmarshal(schema, &schemaMap); err != nil || schemaMap == nil {
			schemaMap = map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
		}
		sanitized, _ := json.Marshal(sanitizeSchema(schemaMap))
		entries = append(entries, KiroToolEntry{
			ToolSpecification: &KiroToolSpecification{
				Name:        t.Name,
				Description: desc,
				InputSchema: KiroInputSchema{JSON: sanitized},
			},
		})
		if len(t.CacheControl) > 0 && cachePoints < 4 {
			entries = append(entries, KiroToolEntry{CachePoint: &KiroCachePoint{Type: "default"}})
			cachePoints++
		}
	}
	if cachePoints == 0 && len(entries) > 0 {
		entries = append(entries, KiroToolEntry{CachePoint: &KiroCachePoint{Type: "default"}})
	}
	return entries
}

// ToKiroPayload 把 Anthropic 请求转换成 Kiro 的 JSON 请求体（不是 event-stream）。
func ToKiroPayload(req *AnthropicRequest, profileArn string) ([]byte, error) {
	if len(req.Messages) == 0 {
		return nil, fmt.Errorf("no messages in request")
	}

	modelID := KiroModelID(req.Model)

	// reasoning effort：显式 output_config.effort 优先；否则开启 thinking 时用 medium。
	effort := ""
	effortExplicit := false
	if req.OutputConfig != nil && req.OutputConfig.Effort != "" {
		effortExplicit = true
		effort = resolveEffort(modelID, req.OutputConfig.Effort)
	}
	if !effortExplicit && thinkingEnabled(req.Thinking) {
		effort = resolveEffort(modelID, "medium")
	}

	msgs := req.Messages
	last := msgs[len(msgs)-1]
	historyMsgs := msgs[:len(msgs)-1]

	// 如果最后一条是 assistant，全部放入历史，并补一个合成的 Continue
	if last.Role == "assistant" {
		historyMsgs = msgs
		last = AnthropicMessage{Role: "user", Content: json.RawMessage(`"Continue"`)}
	}

	var history []KiroHistoryEntry
	for _, m := range historyMsgs {
		text, blocks := parseMessage(m)
		switch m.Role {
		case "user":
			var results []KiroToolResult
			for _, b := range blocks {
				if b.Type == "tool_result" {
					results = append(results, buildToolResult(b.ToolUseID, b.IsError, toolResultText(b.Content)))
				}
			}
			images, err := kiroImages(blocks)
			if err != nil {
				return nil, err
			}
			entry := KiroHistoryEntry{
				UserInputMessage: &KiroUserInputMessage{
					Content: userMessageText(text, images),
					Origin:  originKiroCLI,
					Images:  images,
				},
			}
			if len(results) > 0 {
				entry.UserInputMessage.UserInputMessageContext = &KiroUserInputMessageContext{ToolResults: results}
			}
			history = append(history, entry)
		case "assistant":
			var toolUses []KiroHistoryToolUse
			seedParts := []string{text}
			for _, b := range blocks {
				if b.Type == "tool_use" {
					input := b.Input
					if len(input) == 0 || string(input) == "null" {
						input = json.RawMessage(`{}`)
					}
					toolUses = append(toolUses, KiroHistoryToolUse{
						ToolUseID: b.ID,
						Name:      b.Name,
						Input:     input,
					})
					seedParts = append(seedParts, b.ID)
				}
			}
			history = append(history, KiroHistoryEntry{
				AssistantResponseMessage: &KiroAssistantResponseMessage{
					MessageID: syntheticMessageID(strings.Join(seedParts, ":")),
					Content:   text,
					ToolUses:  toolUses,
				},
			})
		}
	}

	// system prompt 作为历史里的 user + 合成 assistant 确认语（与 kiro-cli 一致）
	if req.System != "" {
		sysPair := []KiroHistoryEntry{
			{UserInputMessage: &KiroUserInputMessage{Content: req.System, Origin: originKiroCLI}},
			{AssistantResponseMessage: &KiroAssistantResponseMessage{
				MessageID: syntheticMessageID(syntheticAck),
				Content:   syntheticAck,
			}},
		}
		history = append(sysPair, history...)
	}

	// 缓存点：工具列表末尾 + system 结束 + 最后一条历史，最多 4 个。
	cachePoints := 0
	for _, t := range req.Tools {
		if len(t.CacheControl) > 0 {
			cachePoints++
		}
	}
	if len(req.Tools) > 0 && cachePoints == 0 {
		cachePoints = 1
	}
	if req.System != "" && len(history) > 1 && cachePoints < 4 {
		if ack := history[1].AssistantResponseMessage; ack != nil && ack.CachePoint == nil {
			ack.CachePoint = &KiroCachePoint{Type: "default"}
			cachePoints++
		}
	}
	if len(history) > 0 && cachePoints < 4 {
		last := &history[len(history)-1]
		if last.UserInputMessage != nil && last.UserInputMessage.CachePoint == nil {
			last.UserInputMessage.CachePoint = &KiroCachePoint{Type: "default"}
			cachePoints++
		} else if last.AssistantResponseMessage != nil && last.AssistantResponseMessage.CachePoint == nil {
			last.AssistantResponseMessage.CachePoint = &KiroCachePoint{Type: "default"}
			cachePoints++
		}
	}

	// 当前消息：文本 + 工具结果 + 工具定义
	lastText, lastBlocks := parseMessage(last)
	lastImages, err := kiroImages(lastBlocks)
	if err != nil {
		return nil, err
	}
	var currentResults []KiroToolResult
	for _, b := range lastBlocks {
		if b.Type == "tool_result" {
			currentResults = append(currentResults, buildToolResult(b.ToolUseID, b.IsError, toolResultText(b.Content)))
		}
	}
	current := KiroUserInputMessage{
		Content: userMessageText(lastText, lastImages),
		ModelID: modelID,
		Origin:  originKiroCLI,
		Images:  lastImages,
	}
	tools := convertTools(req.Tools)
	if len(tools) > 0 || len(currentResults) > 0 {
		ctx := &KiroUserInputMessageContext{}
		if len(tools) > 0 {
			ctx.Tools = tools
		}
		if len(currentResults) > 0 {
			ctx.ToolResults = currentResults
		}
		current.UserInputMessageContext = ctx
	}

	payload := &KiroPayload{
		ProfileArn: profileArn,
		ConversationState: KiroConversationState{
			ChatTriggerType: "MANUAL",
			AgentTaskType:   "vibe",
			CurrentMessage:  KiroCurrentMessage{UserInputMessage: current},
			History:         history,
		},
	}
	if effort != "" {
		payload.AdditionalModelRequestFields = &KiroAdditionalModelRequestFields{
			OutputConfig: &KiroOutputConfig{Effort: effort},
		}
	}
	return json.Marshal(payload)
}

// userMessageText 保证 image-only 消息有非空文本，避免上游拒绝空 content。
func userMessageText(text string, images []KiroImage) string {
	if strings.TrimSpace(text) == "" && len(images) > 0 {
		return "Please analyze the attached image."
	}
	return text
}

// kiroImages 把 Anthropic image 块转换成 Kiro 的 images 数组。
// Kiro 只接受 base64 字节，不抓取远程 URL。
func kiroImages(blocks []AnthropicContentBlock) ([]KiroImage, error) {
	var images []KiroImage
	for _, b := range blocks {
		if b.Type != "image" || b.Source == nil {
			continue
		}
		switch b.Source.Type {
		case "base64":
			if b.Source.Data == "" {
				continue
			}
			format, err := kiroImageFormat(b.Source.MediaType)
			if err != nil {
				return nil, err
			}
			images = append(images, KiroImage{
				Format: format,
				Source: KiroImageSource{Bytes: b.Source.Data},
			})
		case "url":
			return nil, fmt.Errorf("image URL input is not supported; send base64 image data")
		default:
			return nil, fmt.Errorf("unsupported image source type %q", b.Source.Type)
		}
	}
	if len(images) > 10 {
		return nil, fmt.Errorf("too many images: %d (max 10)", len(images))
	}
	return images, nil
}

func kiroImageFormat(mediaType string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "image/png":
		return "png", nil
	case "image/jpeg", "image/jpg":
		return "jpeg", nil
	case "image/gif":
		return "gif", nil
	case "image/webp":
		return "webp", nil
	default:
		return "", fmt.Errorf("unsupported image media type %q", mediaType)
	}
}

// KiroEvent 是从上游事件流解出的一条事件。
type KiroEvent struct {
	Type      string // "delta" | "reasoning" | "usage" | "toolUse" | "done" | 其他
	Content   string // 文本增量
	Thinking  string // reasoningContentEvent → text
	Signature string // reasoningContentEvent → signature
	Redacted  string // reasoningContentEvent → redactedContent（base64）
	ToolUseID string
	ToolName  string
	ToolInput string
	ToolStop  bool
	Done      bool

	// metadataEvent / meteringEvent 的 token 统计
	InputTokens      int
	OutputTokens     int
	TotalTokens      int
	CacheReadTokens  int
	CacheWriteTokens int
	CacheReported    bool
	Credits          float64
}

// ParseKiroEvent decodes one event stream message into a KiroEvent.
func ParseKiroEvent(msg EventMessage) (*KiroEvent, error) {
	eventType := msg.Headers[":event-type"]
	switch eventType {
	case "assistantResponseEvent":
		var payload struct {
			Content string `json:"content"`
		}
		if err := json.Unmarshal(msg.Payload, &payload); err != nil {
			return nil, err
		}
		return &KiroEvent{Type: "delta", Content: payload.Content}, nil
	case "reasoningContentEvent":
		var payload struct {
			Text            string `json:"text"`
			Signature       string `json:"signature"`
			RedactedContent string `json:"redactedContent"`
		}
		if err := json.Unmarshal(msg.Payload, &payload); err != nil {
			return nil, err
		}
		return &KiroEvent{
			Type:      "reasoning",
			Thinking:  payload.Text,
			Signature: payload.Signature,
			Redacted:  payload.RedactedContent,
		}, nil
	case "toolUseEvent":
		var raw struct {
			ToolUseID string          `json:"toolUseId"`
			Name      string          `json:"name"`
			Input     json.RawMessage `json:"input"`
			Stop      bool            `json:"stop"`
		}
		if err := json.Unmarshal(msg.Payload, &raw); err != nil {
			return nil, err
		}
		ev := &KiroEvent{
			Type:      "toolUse",
			ToolUseID: raw.ToolUseID,
			ToolName:  raw.Name,
			ToolStop:  raw.Stop,
		}
		if len(raw.Input) > 0 {
			s := string(raw.Input)
			if strings.HasPrefix(s, `"`) {
				var decoded string
				if json.Unmarshal(raw.Input, &decoded) == nil {
					s = decoded
				}
			}
			ev.ToolInput = s
		}
		return ev, nil
	case "metadataEvent":
		var payload struct {
			TokenUsage *struct {
				UncachedInputTokens   *int `json:"uncachedInputTokens"`
				OutputTokens          *int `json:"outputTokens"`
				TotalTokens           *int `json:"totalTokens"`
				CacheReadInputTokens  *int `json:"cacheReadInputTokens"`
				CacheWriteInputTokens *int `json:"cacheWriteInputTokens"`
			} `json:"tokenUsage"`
		}
		if err := json.Unmarshal(msg.Payload, &payload); err != nil {
			return nil, err
		}
		if payload.TokenUsage == nil {
			return &KiroEvent{Type: "usage"}, nil
		}
		tu := payload.TokenUsage
		ev := &KiroEvent{
			Type:          "usage",
			CacheReported: tu.CacheReadInputTokens != nil || tu.CacheWriteInputTokens != nil,
		}
		if tu.UncachedInputTokens != nil {
			ev.InputTokens = *tu.UncachedInputTokens
		}
		if tu.OutputTokens != nil {
			ev.OutputTokens = *tu.OutputTokens
		}
		if tu.TotalTokens != nil {
			ev.TotalTokens = *tu.TotalTokens
		}
		if tu.CacheReadInputTokens != nil {
			ev.CacheReadTokens = *tu.CacheReadInputTokens
		}
		if tu.CacheWriteInputTokens != nil {
			ev.CacheWriteTokens = *tu.CacheWriteInputTokens
		}
		return ev, nil
	case "meteringEvent":
		var payload struct {
			Usage        float64 `json:"usage"`
			InputTokens  int     `json:"inputTokens"`
			OutputTokens int     `json:"outputTokens"`
		}
		if err := json.Unmarshal(msg.Payload, &payload); err != nil {
			return nil, err
		}
		return &KiroEvent{
			Type:         "usage",
			InputTokens:  payload.InputTokens,
			OutputTokens: payload.OutputTokens,
			Credits:      payload.Usage,
		}, nil
	case "messageMetadataEvent", "contextUsageEvent":
		return &KiroEvent{Type: eventType}, nil
	case "endEvent", "":
		return &KiroEvent{Type: "done", Done: true}, nil
	default:
		return &KiroEvent{Type: eventType}, nil
	}
}

// ── Anthropic SSE 输出 ──

func sse(event, data string) string {
	return "event: " + event + "\ndata: " + data + "\n\n"
}

// NewAnthropicMessageID 生成 Anthropic 风格的唯一消息 ID。
func NewAnthropicMessageID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err == nil {
		return "msg_" + hex.EncodeToString(b[:])
	}
	return fmt.Sprintf("msg_%d", time.Now().UnixNano())
}

// AnthropicSSEStart 返回流开始事件（含 usage 字段，与官方一致）。
func AnthropicSSEStart(model string) string {
	return AnthropicSSEStartWithUsage(model, nil)
}

// AnthropicSSEStartWithUsage 允许在 message_start 中带 input/cache usage。
func AnthropicSSEStartWithUsage(model string, usage map[string]int) string {
	if usage == nil {
		usage = map[string]int{}
	}
	if _, ok := usage["input_tokens"]; !ok {
		usage["input_tokens"] = 0
	}
	if _, ok := usage["output_tokens"]; !ok {
		usage["output_tokens"] = 0
	}
	msg1, _ := json.Marshal(map[string]interface{}{
		"type": "message_start",
		"message": map[string]interface{}{
			"id":            NewAnthropicMessageID(),
			"type":          "message",
			"role":          "assistant",
			"model":         model,
			"content":       []interface{}{},
			"stop_reason":   nil,
			"stop_sequence": nil,
			"usage":         usage,
		},
	})
	return sse("message_start", string(msg1))
}

// AnthropicTextStart 返回文本内容块开始事件。
func AnthropicTextStart(index int) string {
	data, _ := json.Marshal(map[string]interface{}{
		"type":          "content_block_start",
		"index":         index,
		"content_block": map[string]string{"type": "text", "text": ""},
	})
	return sse("content_block_start", string(data))
}

// AnthropicTextDelta 返回文本增量事件。
func AnthropicTextDelta(index int, text string) string {
	data, _ := json.Marshal(map[string]interface{}{
		"type":  "content_block_delta",
		"index": index,
		"delta": map[string]string{"type": "text_delta", "text": text},
	})
	return sse("content_block_delta", string(data))
}

// AnthropicThinkingStart 返回思考块开始事件。
func AnthropicThinkingStart(index int, signature string) string {
	block := map[string]interface{}{"type": "thinking", "thinking": ""}
	if signature != "" {
		block["signature"] = signature
	}
	data, _ := json.Marshal(map[string]interface{}{
		"type":          "content_block_start",
		"index":         index,
		"content_block": block,
	})
	return sse("content_block_start", string(data))
}

// AnthropicThinkingDelta 返回思考增量事件。
func AnthropicThinkingDelta(index int, text string) string {
	data, _ := json.Marshal(map[string]interface{}{
		"type":  "content_block_delta",
		"index": index,
		"delta": map[string]string{"type": "thinking_delta", "thinking": text},
	})
	return sse("content_block_delta", string(data))
}

// AnthropicSignatureDelta 返回思考签名事件。
func AnthropicSignatureDelta(index int, signature string) string {
	data, _ := json.Marshal(map[string]interface{}{
		"type":  "content_block_delta",
		"index": index,
		"delta": map[string]string{"type": "signature_delta", "signature": signature},
	})
	return sse("content_block_delta", string(data))
}

// AnthropicRedactedStart 返回 redacted_thinking 块开始事件。
func AnthropicRedactedStart(index int, data string) string {
	block, _ := json.Marshal(map[string]interface{}{
		"type":          "content_block_start",
		"index":         index,
		"content_block": map[string]string{"type": "redacted_thinking", "data": data},
	})
	return sse("content_block_start", string(block))
}

// AnthropicToolStart 返回工具调用块开始事件。
func AnthropicToolStart(index int, toolUseID, name string) string {
	data, _ := json.Marshal(map[string]interface{}{
		"type":  "content_block_start",
		"index": index,
		"content_block": map[string]interface{}{
			"type":  "tool_use",
			"id":    toolUseID,
			"name":  name,
			"input": map[string]interface{}{},
		},
	})
	return sse("content_block_start", string(data))
}

// AnthropicInputDelta 返回工具入参 JSON 增量。
func AnthropicInputDelta(index int, partialJSON string) string {
	data, _ := json.Marshal(map[string]interface{}{
		"type":  "content_block_delta",
		"index": index,
		"delta": map[string]string{"type": "input_json_delta", "partial_json": partialJSON},
	})
	return sse("content_block_delta", string(data))
}

// AnthropicBlockStop 返回内容块结束事件。
func AnthropicBlockStop(index int) string {
	data, _ := json.Marshal(map[string]interface{}{"type": "content_block_stop", "index": index})
	return sse("content_block_stop", string(data))
}

// AnthropicSSEStop 返回流结束事件。
func AnthropicSSEStop(stopReason string, outputTokens int) string {
	return AnthropicSSEStopWithUsage(stopReason, outputTokens, nil)
}

// AnthropicSSEStopWithUsage 在 message_delta 中带上 output 及 input/cache usage。
func AnthropicSSEStopWithUsage(stopReason string, outputTokens int, usage map[string]int) string {
	if stopReason == "" {
		stopReason = "end_turn"
	}
	if usage == nil {
		usage = map[string]int{}
	}
	usage["output_tokens"] = outputTokens
	msg2, _ := json.Marshal(map[string]interface{}{
		"type":  "message_delta",
		"delta": map[string]interface{}{"stop_reason": stopReason, "stop_sequence": nil},
		"usage": usage,
	})
	msg3, _ := json.Marshal(map[string]interface{}{"type": "message_stop"})
	return sse("message_delta", string(msg2)) + sse("message_stop", string(msg3))
}
