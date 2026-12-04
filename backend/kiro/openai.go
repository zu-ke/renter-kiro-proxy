package kiro

import (
	"encoding/json"
	"fmt"
	"strings"
)

// ── OpenAI Chat Completions 兼容层 ──
//
// 上游 Kiro 只有 Claude 模型，这里做的是协议适配：
// OpenAI 请求 -> 内部 Anthropic 结构 -> Kiro payload。

type OpenAIChatRequest struct {
	Model               string              `json:"model"`
	Messages            []OpenAIMessage     `json:"messages"`
	MaxTokens           int                 `json:"max_tokens"`
	MaxCompletionTokens int                 `json:"max_completion_tokens"`
	Stream              bool                `json:"stream"`
	StreamOptions       *OpenAIStreamOption `json:"stream_options,omitempty"`
	Tools               []OpenAITool        `json:"tools,omitempty"`
	ToolChoice          json.RawMessage     `json:"tool_choice,omitempty"`
	ResponseFormat      json.RawMessage     `json:"response_format,omitempty"`
}

type OpenAIStreamOption struct {
	IncludeUsage bool `json:"include_usage"`
}

type OpenAIMessage struct {
	Role       string           `json:"role"`
	Content    json.RawMessage  `json:"content"`
	ToolCalls  []OpenAIToolCall `json:"tool_calls,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
	Name       string           `json:"name,omitempty"`
}

type OpenAIToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type OpenAITool struct {
	Type     string         `json:"type"`
	Function OpenAIFunction `json:"function"`
}

type OpenAIFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

// openAIContentText 提取 OpenAI 消息内容中的文本；图片等暂不支持。
func openAIContentText(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s, nil
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parts); err != nil {
		return "", fmt.Errorf("unsupported message content")
	}
	var sb strings.Builder
	for _, p := range parts {
		switch p.Type {
		case "text", "input_text", "output_text":
			sb.WriteString(p.Text)
		case "image_url", "input_image", "image":
			return "", fmt.Errorf("image input is not supported by this proxy")
		default:
			if p.Text != "" {
				sb.WriteString(p.Text)
			}
		}
	}
	return sb.String(), nil
}

func textMessage(role, text string) AnthropicMessage {
	b, _ := json.Marshal(text)
	return AnthropicMessage{Role: role, Content: b}
}

func openAIToolsToAnthropic(tools []OpenAITool) []AnthropicTool {
	out := make([]AnthropicTool, 0, len(tools))
	for _, t := range tools {
		if t.Type != "" && t.Type != "function" {
			continue
		}
		if t.Function.Name == "" {
			continue
		}
		schema := t.Function.Parameters
		if len(schema) == 0 || string(schema) == "null" {
			schema = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		out = append(out, AnthropicTool{
			Name:        t.Function.Name,
			Description: t.Function.Description,
			InputSchema: schema,
		})
	}
	return out
}

func openAIToolChoiceToAnthropic(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		switch s {
		case "auto":
			return json.RawMessage(`{"type":"auto"}`)
		case "none":
			return json.RawMessage(`{"type":"none"}`)
		case "required", "any":
			return json.RawMessage(`{"type":"any"}`)
		}
		return nil
	}
	var obj struct {
		Type     string `json:"type"`
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil && obj.Type == "function" && obj.Function.Name != "" {
		b, _ := json.Marshal(map[string]string{"type": "tool", "name": obj.Function.Name})
		return b
	}
	return nil
}

// OpenAIToAnthropic 把 OpenAI Chat Completions 请求转换成内部 Anthropic 结构。
func OpenAIToAnthropic(req *OpenAIChatRequest) (*AnthropicRequest, error) {
	if len(req.Messages) == 0 {
		return nil, fmt.Errorf("messages array is required")
	}

	out := &AnthropicRequest{Model: req.Model, Stream: req.Stream}
	switch {
	case req.MaxCompletionTokens > 0:
		out.MaxTokens = req.MaxCompletionTokens
	case req.MaxTokens > 0:
		out.MaxTokens = req.MaxTokens
	default:
		out.MaxTokens = 4096
	}

	var systemParts []string
	msgs := make([]AnthropicMessage, 0, len(req.Messages))

	// 连续的 tool 消息合并成一条带多个 tool_result 的 user 消息。
	var pendingResults []AnthropicContentBlock
	flushResults := func() {
		if len(pendingResults) == 0 {
			return
		}
		b, _ := json.Marshal(pendingResults)
		msgs = append(msgs, AnthropicMessage{Role: "user", Content: b})
		pendingResults = nil
	}

	for _, m := range req.Messages {
		switch m.Role {
		case "system", "developer":
			flushResults()
			text, err := openAIContentText(m.Content)
			if err != nil {
				return nil, err
			}
			if text != "" {
				systemParts = append(systemParts, text)
			}
		case "user":
			flushResults()
			text, err := openAIContentText(m.Content)
			if err != nil {
				return nil, err
			}
			msgs = append(msgs, textMessage("user", text))
		case "assistant":
			flushResults()
			text, err := openAIContentText(m.Content)
			if err != nil {
				return nil, err
			}
			blocks := make([]AnthropicContentBlock, 0, 1+len(m.ToolCalls))
			if text != "" {
				blocks = append(blocks, AnthropicContentBlock{Type: "text", Text: text})
			}
			for i, tc := range m.ToolCalls {
				if tc.Function.Name == "" {
					continue
				}
				input := json.RawMessage(tc.Function.Arguments)
				if len(input) == 0 || string(input) == "null" || !json.Valid(input) {
					input = json.RawMessage(`{}`)
				}
				id := tc.ID
				if id == "" {
					id = fmt.Sprintf("call_%d", i+1)
				}
				blocks = append(blocks, AnthropicContentBlock{
					Type:  "tool_use",
					ID:    id,
					Name:  tc.Function.Name,
					Input: input,
				})
			}
			if len(blocks) == 0 {
				continue
			}
			b, _ := json.Marshal(blocks)
			msgs = append(msgs, AnthropicMessage{Role: "assistant", Content: b})
		case "tool", "function":
			text, err := openAIContentText(m.Content)
			if err != nil {
				return nil, err
			}
			id := m.ToolCallID
			if id == "" {
				id = "call_" + m.Name
			}
			pendingResults = append(pendingResults, AnthropicContentBlock{
				Type:      "tool_result",
				ToolUseID: id,
				Content:   text,
			})
		default:
			return nil, fmt.Errorf("unsupported role %q", m.Role)
		}
	}
	flushResults()

	if len(msgs) == 0 {
		return nil, fmt.Errorf("messages array is required")
	}

	out.Messages = msgs
	out.System = strings.Join(systemParts, "\n\n")
	out.Tools = openAIToolsToAnthropic(req.Tools)
	out.ToolChoice = openAIToolChoiceToAnthropic(req.ToolChoice)
	return out, nil
}
