package kiro

import (
	"encoding/json"
	"fmt"
	"strings"
)

// ── Gemini generateContent 兼容层 ──

type GeminiRequest struct {
	Contents          []GeminiContent         `json:"contents"`
	SystemInstruction *GeminiContent          `json:"systemInstruction,omitempty"`
	Tools             []GeminiTool            `json:"tools,omitempty"`
	ToolConfig        *GeminiToolConfig       `json:"toolConfig,omitempty"`
	GenerationConfig  *GeminiGenerationConfig `json:"generationConfig,omitempty"`
}

type GeminiContent struct {
	Role  string       `json:"role"`
	Parts []GeminiPart `json:"parts"`
}

type GeminiPart struct {
	Text             string                  `json:"text,omitempty"`
	FunctionCall     *GeminiFunctionCall     `json:"functionCall,omitempty"`
	FunctionResponse *GeminiFunctionResponse `json:"functionResponse,omitempty"`
	InlineData       json.RawMessage         `json:"inlineData,omitempty"`
	FileData         json.RawMessage         `json:"fileData,omitempty"`
}

type GeminiFunctionCall struct {
	Name string                 `json:"name"`
	Args map[string]interface{} `json:"args,omitempty"`
}

type GeminiFunctionResponse struct {
	Name     string                 `json:"name"`
	Response map[string]interface{} `json:"response,omitempty"`
}

type GeminiTool struct {
	FunctionDeclarations []GeminiFunctionDeclaration `json:"functionDeclarations"`
}

type GeminiFunctionDeclaration struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

type GeminiToolConfig struct {
	FunctionCallingConfig *GeminiFunctionCallingConfig `json:"functionCallingConfig,omitempty"`
}

type GeminiFunctionCallingConfig struct {
	Mode                 string   `json:"mode,omitempty"`
	AllowedFunctionNames []string `json:"allowedFunctionNames,omitempty"`
}

type GeminiGenerationConfig struct {
	MaxOutputTokens  int             `json:"maxOutputTokens,omitempty"`
	Temperature      float64         `json:"temperature,omitempty"`
	TopP             float64         `json:"topP,omitempty"`
	StopSequences    []string        `json:"stopSequences,omitempty"`
	ResponseMimeType string          `json:"responseMimeType,omitempty"`
	ResponseSchema   json.RawMessage `json:"responseSchema,omitempty"`
}

func geminiPartsText(parts []GeminiPart) string {
	var sb strings.Builder
	for _, p := range parts {
		sb.WriteString(p.Text)
	}
	return sb.String()
}

// GeminiToAnthropic 把 Gemini generateContent 请求转换成内部 Anthropic 结构。
// Gemini 不携带工具调用 ID，按函数名维护队列，把 functionResponse 匹配回对应的 tool_use。
func GeminiToAnthropic(req *GeminiRequest) (*AnthropicRequest, error) {
	if len(req.Contents) == 0 {
		return nil, fmt.Errorf("contents is required")
	}

	out := &AnthropicRequest{}
	if req.GenerationConfig != nil && req.GenerationConfig.MaxOutputTokens > 0 {
		out.MaxTokens = req.GenerationConfig.MaxOutputTokens
	} else {
		out.MaxTokens = 4096
	}
	if req.SystemInstruction != nil {
		out.System = geminiPartsText(req.SystemInstruction.Parts)
	}

	// name -> 尚未被 functionResponse 消费的 tool_use id 队列
	idQueues := map[string][]string{}
	toolCounter := 0

	for _, c := range req.Contents {
		role := c.Role
		if role == "" {
			role = "user"
		}
		if role == "model" {
			role = "assistant"
		}

		var text string
		blocks := make([]AnthropicContentBlock, 0, len(c.Parts))
		for _, p := range c.Parts {
			if len(p.InlineData) > 0 || len(p.FileData) > 0 {
				return nil, fmt.Errorf("image/file input is not supported by this proxy")
			}
			switch {
			case p.FunctionCall != nil:
				if p.FunctionCall.Name == "" {
					continue
				}
				toolCounter++
				id := fmt.Sprintf("call_%d", toolCounter)
				idQueues[p.FunctionCall.Name] = append(idQueues[p.FunctionCall.Name], id)
				args, _ := json.Marshal(p.FunctionCall.Args)
				if len(args) == 0 || string(args) == "null" {
					args = []byte("{}")
				}
				blocks = append(blocks, AnthropicContentBlock{
					Type:  "tool_use",
					ID:    id,
					Name:  p.FunctionCall.Name,
					Input: args,
				})
			case p.FunctionResponse != nil:
				if p.FunctionResponse.Name == "" {
					continue
				}
				id := ""
				if q := idQueues[p.FunctionResponse.Name]; len(q) > 0 {
					id = q[0]
					idQueues[p.FunctionResponse.Name] = q[1:]
				}
				if id == "" {
					id = "call_" + p.FunctionResponse.Name
				}
				respBytes, _ := json.Marshal(p.FunctionResponse.Response)
				blocks = append(blocks, AnthropicContentBlock{
					Type:      "tool_result",
					ToolUseID: id,
					Content:   string(respBytes),
				})
			default:
				text += p.Text
			}
		}

		if text != "" {
			blocks = append([]AnthropicContentBlock{{Type: "text", Text: text}}, blocks...)
		}
		if len(blocks) == 0 {
			out.Messages = append(out.Messages, textMessage(role, ""))
			continue
		}
		b, _ := json.Marshal(blocks)
		out.Messages = append(out.Messages, AnthropicMessage{Role: role, Content: b})
	}

	for _, t := range req.Tools {
		for _, fd := range t.FunctionDeclarations {
			if fd.Name == "" {
				continue
			}
			schema := fd.Parameters
			if len(schema) == 0 || string(schema) == "null" {
				schema = json.RawMessage(`{"type":"object","properties":{}}`)
			}
			out.Tools = append(out.Tools, AnthropicTool{
				Name:        fd.Name,
				Description: fd.Description,
				InputSchema: schema,
			})
		}
	}

	if tc := req.ToolConfig; tc != nil && tc.FunctionCallingConfig != nil {
		cfg := tc.FunctionCallingConfig
		switch strings.ToUpper(cfg.Mode) {
		case "NONE":
			out.ToolChoice = json.RawMessage(`{"type":"none"}`)
		case "ANY":
			if len(cfg.AllowedFunctionNames) == 1 {
				b, _ := json.Marshal(map[string]string{"type": "tool", "name": cfg.AllowedFunctionNames[0]})
				out.ToolChoice = b
			} else {
				out.ToolChoice = json.RawMessage(`{"type":"any"}`)
			}
		case "AUTO":
			out.ToolChoice = json.RawMessage(`{"type":"auto"}`)
		}
	}

	if len(out.Messages) == 0 {
		return nil, fmt.Errorf("contents is required")
	}
	return out, nil
}
