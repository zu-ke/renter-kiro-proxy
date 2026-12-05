package kiro

import (
	"encoding/json"
	"fmt"
	"strings"
)

// UnmarshalJSON 兼容 Anthropic 官方 system 的两种写法：
//   - "system": "纯文本"
//   - "system": [{"type":"text","text":"...","cache_control":{...}}]
//
// 部分客户端还会把 system 作为 messages 里的 role:"system" 传入，
// 这里一并合并进 system prompt，避免被当成普通消息丢弃。
func (r *AnthropicRequest) UnmarshalJSON(data []byte) error {
	type alias AnthropicRequest
	var aux struct {
		*alias
		System json.RawMessage `json:"system"`
	}
	aux.alias = (*alias)(r)
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}

	system, err := decodeAnthropicSystem(aux.System)
	if err != nil {
		return err
	}
	r.System = system

	if len(r.Messages) > 0 {
		kept := make([]AnthropicMessage, 0, len(r.Messages))
		for _, m := range r.Messages {
			if !strings.EqualFold(m.Role, "system") {
				kept = append(kept, m)
				continue
			}
			text, _ := parseMessage(m)
			text = strings.TrimSpace(text)
			if text == "" {
				continue
			}
			if r.System != "" {
				r.System += "\n\n"
			}
			r.System += text
		}
		r.Messages = kept
	}
	return nil
}

func decodeAnthropicSystem(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", nil
	}

	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return text, nil
	}

	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return "", fmt.Errorf("system must be a string or an array of text blocks")
	}

	parts := make([]string, 0, len(items))
	for i, item := range items {
		var s string
		if err := json.Unmarshal(item, &s); err == nil {
			if s != "" {
				parts = append(parts, s)
			}
			continue
		}
		var block struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal(item, &block); err != nil {
			return "", fmt.Errorf("invalid system block %d: %w", i, err)
		}
		if block.Text != "" {
			parts = append(parts, block.Text)
		}
	}
	return strings.Join(parts, "\n\n"), nil
}
