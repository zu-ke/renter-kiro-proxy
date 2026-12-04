package kiro

import (
	"encoding/json"
	"strings"
	"testing"
)

func decodeKiroPayload(t *testing.T, conv *AnthropicRequest) map[string]interface{} {
	t.Helper()
	b, err := ToKiroPayload(conv, "arn:aws:test")
	if err != nil {
		t.Fatalf("ToKiroPayload: %v", err)
	}
	var p map[string]interface{}
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatalf("payload JSON: %v", err)
	}
	return p
}

func TestOpenAIToAnthropicSystemToolsAndChoice(t *testing.T) {
	req := &OpenAIChatRequest{
		Model: "claude-sonnet-4-6",
		Messages: []OpenAIMessage{
			{Role: "system", Content: json.RawMessage(`"You are helpful."`)},
			{Role: "user", Content: json.RawMessage(`"What is the weather?"`)},
		},
		Tools: []OpenAITool{{
			Type: "function",
			Function: OpenAIFunction{
				Name:        "get_weather",
				Description: "Get weather",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}`),
			},
		}},
		ToolChoice: json.RawMessage(`{"type":"function","function":{"name":"get_weather"}}`),
	}

	conv, err := OpenAIToAnthropic(req)
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	if conv.System != "You are helpful." {
		t.Errorf("system = %q", conv.System)
	}
	if len(conv.Tools) != 1 || conv.Tools[0].Name != "get_weather" {
		t.Fatalf("tools = %+v", conv.Tools)
	}
	var choice map[string]string
	if err := json.Unmarshal(conv.ToolChoice, &choice); err != nil {
		t.Fatalf("tool choice: %v", err)
	}
	if choice["type"] != "tool" || choice["name"] != "get_weather" {
		t.Errorf("tool choice = %v", choice)
	}

	p := decodeKiroPayload(t, conv)
	cs := p["conversationState"].(map[string]interface{})
	current := cs["currentMessage"].(map[string]interface{})["userInputMessage"].(map[string]interface{})
	ctx, ok := current["userInputMessageContext"].(map[string]interface{})
	if !ok {
		t.Fatal("missing userInputMessageContext")
	}
	tools, ok := ctx["tools"].([]interface{})
	if !ok || len(tools) != 2 {
		t.Fatalf("payload tools = %v", ctx["tools"])
	}
	if _, ok := tools[0].(map[string]interface{})["toolSpecification"]; !ok {
		t.Fatalf("first tool entry = %v", tools[0])
	}
	cp, ok := tools[1].(map[string]interface{})["cachePoint"].(map[string]interface{})
	if !ok || cp["type"] != "default" {
		t.Fatalf("expected trailing cachePoint, got %v", tools[1])
	}
	if current["modelId"] != "claude-sonnet-4.6" {
		t.Errorf("modelId = %v", current["modelId"])
	}
}

func TestOpenAIToAnthropicToolRoundTrip(t *testing.T) {
	call := OpenAIToolCall{ID: "call_1", Type: "function"}
	call.Function.Name = "get_weather"
	call.Function.Arguments = `{"city":"Tokyo"}`

	req := &OpenAIChatRequest{
		Model: "claude-sonnet-4-6",
		Messages: []OpenAIMessage{
			{Role: "user", Content: json.RawMessage(`"Weather in Tokyo?"`)},
			{Role: "assistant", Content: json.RawMessage(`null`), ToolCalls: []OpenAIToolCall{call}},
			{Role: "tool", ToolCallID: "call_1", Content: json.RawMessage(`"{\"temp\":21}"`)},
		},
	}

	conv, err := OpenAIToAnthropic(req)
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	if len(conv.Messages) != 3 {
		t.Fatalf("messages = %d", len(conv.Messages))
	}
	var assistant []AnthropicContentBlock
	if err := json.Unmarshal(conv.Messages[1].Content, &assistant); err != nil {
		t.Fatalf("assistant blocks: %v", err)
	}
	if len(assistant) != 1 || assistant[0].Type != "tool_use" || assistant[0].ID != "call_1" {
		t.Fatalf("assistant blocks = %+v", assistant)
	}
	var result []AnthropicContentBlock
	if err := json.Unmarshal(conv.Messages[2].Content, &result); err != nil {
		t.Fatalf("result blocks: %v", err)
	}
	if len(result) != 1 || result[0].Type != "tool_result" || result[0].ToolUseID != "call_1" {
		t.Fatalf("result blocks = %+v", result)
	}

	p := decodeKiroPayload(t, conv)
	cs := p["conversationState"].(map[string]interface{})
	history := cs["history"].([]interface{})
	if len(history) != 2 {
		t.Fatalf("history = %d", len(history))
	}
	assistantEntry := history[1].(map[string]interface{})["assistantResponseMessage"].(map[string]interface{})
	uses := assistantEntry["toolUses"].([]interface{})
	if len(uses) != 1 || uses[0].(map[string]interface{})["toolUseId"] != "call_1" {
		t.Fatalf("toolUses = %v", uses)
	}
	current := cs["currentMessage"].(map[string]interface{})["userInputMessage"].(map[string]interface{})
	ctx := current["userInputMessageContext"].(map[string]interface{})
	results := ctx["toolResults"].([]interface{})
	if len(results) != 1 || results[0].(map[string]interface{})["toolUseId"] != "call_1" {
		t.Fatalf("toolResults = %v", results)
	}
}

func TestOpenAIRejectsImageInput(t *testing.T) {
	req := &OpenAIChatRequest{
		Model: "claude-sonnet-4-6",
		Messages: []OpenAIMessage{{
			Role:    "user",
			Content: json.RawMessage(`[{"type":"text","text":"look"},{"type":"image_url","image_url":{"url":"https://example.com/a.png"}}]`),
		}},
	}
	_, err := OpenAIToAnthropic(req)
	if err == nil || !strings.Contains(err.Error(), "image input") {
		t.Fatalf("err = %v", err)
	}
}

func TestGeminiToAnthropicFunctionRoundTrip(t *testing.T) {
	req := &GeminiRequest{
		SystemInstruction: &GeminiContent{Parts: []GeminiPart{{Text: "be brief"}}},
		Contents: []GeminiContent{
			{Role: "user", Parts: []GeminiPart{{Text: "Weather in Tokyo?"}}},
			{Role: "model", Parts: []GeminiPart{{FunctionCall: &GeminiFunctionCall{
				Name: "get_weather",
				Args: map[string]interface{}{"city": "Tokyo"},
			}}}},
			{Role: "user", Parts: []GeminiPart{{FunctionResponse: &GeminiFunctionResponse{
				Name:     "get_weather",
				Response: map[string]interface{}{"temp": 21},
			}}}},
		},
		Tools: []GeminiTool{{FunctionDeclarations: []GeminiFunctionDeclaration{{
			Name:        "get_weather",
			Description: "Get weather",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"city":{"type":"string"}}}`),
		}}}},
		ToolConfig: &GeminiToolConfig{FunctionCallingConfig: &GeminiFunctionCallingConfig{Mode: "AUTO"}},
	}

	conv, err := GeminiToAnthropic(req)
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	if conv.System != "be brief" {
		t.Errorf("system = %q", conv.System)
	}
	if len(conv.Tools) != 1 || conv.Tools[0].Name != "get_weather" {
		t.Fatalf("tools = %+v", conv.Tools)
	}
	if len(conv.Messages) != 3 {
		t.Fatalf("messages = %d", len(conv.Messages))
	}

	var modelBlocks []AnthropicContentBlock
	if err := json.Unmarshal(conv.Messages[1].Content, &modelBlocks); err != nil {
		t.Fatalf("model blocks: %v", err)
	}
	if len(modelBlocks) != 1 || modelBlocks[0].Type != "tool_use" || modelBlocks[0].ID == "" {
		t.Fatalf("model blocks = %+v", modelBlocks)
	}
	callID := modelBlocks[0].ID

	var userBlocks []AnthropicContentBlock
	if err := json.Unmarshal(conv.Messages[2].Content, &userBlocks); err != nil {
		t.Fatalf("user blocks: %v", err)
	}
	if len(userBlocks) != 1 || userBlocks[0].Type != "tool_result" || userBlocks[0].ToolUseID != callID {
		t.Fatalf("user blocks = %+v (callID %s)", userBlocks, callID)
	}

	p := decodeKiroPayload(t, conv)
	cs := p["conversationState"].(map[string]interface{})
	history := cs["history"].([]interface{})

	var uses []interface{}
	for _, entry := range history {
		m, ok := entry.(map[string]interface{})["assistantResponseMessage"].(map[string]interface{})
		if !ok {
			continue
		}
		if u, ok := m["toolUses"].([]interface{}); ok && len(u) > 0 {
			uses = u
		}
	}
	if len(uses) != 1 || uses[0].(map[string]interface{})["toolUseId"] != callID {
		t.Fatalf("toolUses = %v", uses)
	}
}

func TestGeminiRejectsInlineData(t *testing.T) {
	req := &GeminiRequest{
		Contents: []GeminiContent{{
			Role: "user",
			Parts: []GeminiPart{{
				InlineData: json.RawMessage(`{"mimeType":"image/png","data":"AAAA"}`),
			}},
		}},
	}
	_, err := GeminiToAnthropic(req)
	if err == nil || !strings.Contains(err.Error(), "image/file input") {
		t.Fatalf("err = %v", err)
	}
}

func TestParseKiroReasoningEvent(t *testing.T) {
	msg := EventMessage{
		Headers: map[string]string{":event-type": "reasoningContentEvent"},
		Payload: []byte(`{"text":"Let me think","signature":"sig_123","redactedContent":"blob"}`),
	}
	ev, err := ParseKiroEvent(msg)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if ev.Type != "reasoning" || ev.Thinking != "Let me think" {
		t.Fatalf("event = %+v", ev)
	}
	if ev.Signature != "sig_123" || ev.Redacted != "blob" {
		t.Fatalf("signature/redacted = %q/%q", ev.Signature, ev.Redacted)
	}
}

func payloadEffort(t *testing.T, p map[string]interface{}) string {
	t.Helper()
	amrf, ok := p["additionalModelRequestFields"].(map[string]interface{})
	if !ok {
		return ""
	}
	oc, ok := amrf["output_config"].(map[string]interface{})
	if !ok {
		return ""
	}
	effort, _ := oc["effort"].(string)
	return effort
}

func TestToKiroPayloadEffort(t *testing.T) {
	cases := []struct {
		name     string
		model    string
		effort   string
		thinking string
		want     string
	}{
		{"explicit xhigh", "claude-opus-5-5", "xhigh", "", "xhigh"},
		{"xhigh clamps to max", "claude-sonnet-4-6", "xhigh", "", "max"},
		{"thinking defaults to medium", "claude-opus-5-5", "", "adaptive", "medium"},
		{"explicit invalid dropped", "claude-opus-5-5", "bogus", "adaptive", ""},
		{"unsupported model", "claude-opus-4-5", "high", "", ""},
		{"auto model", "auto", "high", "", ""},
		{"none invalid for claude", "claude-opus-5-5", "none", "", ""},
		{"thinking disabled", "claude-opus-5-5", "", "disabled", ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := &AnthropicRequest{
				Model:    tc.model,
				Messages: []AnthropicMessage{{Role: "user", Content: json.RawMessage(`"hi"`)}},
			}
			if tc.effort != "" {
				req.OutputConfig = &AnthropicOutputConfig{Effort: tc.effort}
			}
			if tc.thinking != "" {
				b, _ := json.Marshal(map[string]string{"type": tc.thinking})
				req.Thinking = b
			}
			p := decodeKiroPayload(t, req)
			if got := payloadEffort(t, p); got != tc.want {
				t.Fatalf("effort = %q, want %q", got, tc.want)
			}
		})
	}
}
