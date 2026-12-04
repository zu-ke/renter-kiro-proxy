package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"renter-kiro-proxy/kiro"
	"renter-kiro-proxy/structured"
)

func textEvent(content string) kiro.EventMessage {
	payload, _ := json.Marshal(map[string]string{"content": content})
	return kiro.EventMessage{
		Headers: map[string]string{":event-type": "assistantResponseEvent"},
		Payload: payload,
	}
}

func toolEvent(id, name, input string, stop bool) kiro.EventMessage {
	payload, _ := json.Marshal(map[string]interface{}{
		"toolUseId": id,
		"name":      name,
		"input":     input,
		"stop":      stop,
	})
	return kiro.EventMessage{
		Headers: map[string]string{":event-type": "toolUseEvent"},
		Payload: payload,
	}
}

func kiroStream(events ...kiro.EventMessage) io.Reader {
	var buf bytes.Buffer
	for _, e := range events {
		buf.Write(kiro.EncodeEventMessage(e))
	}
	buf.Write(kiro.EncodeEventMessage(kiro.EventMessage{
		Headers: map[string]string{":event-type": "endEvent"},
		Payload: []byte(`{}`),
	}))
	return bytes.NewReader(buf.Bytes())
}

func testSpec(t *testing.T) *structured.Spec {
	t.Helper()
	return &structured.Spec{
		Schema: json.RawMessage(`{"type":"object","properties":{"a":{"type":"integer"}},"required":["a"],"additionalProperties":false}`),
	}
}

func TestCollectStructuredNormalizesAndValidates(t *testing.T) {
	out, err := collectStructured(kiroStream(textEvent("```json\n{\"a\":1}\n```")), testSpec(t), nil)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if out.Text != `{"a":1}` {
		t.Fatalf("text = %q", out.Text)
	}

	_, err = collectStructured(kiroStream(textEvent(`{"a":"not-int"}`)), testSpec(t), nil)
	if err == nil {
		t.Fatal("expected schema validation error")
	}
}

func TestCollectStructuredToolBranch(t *testing.T) {
	out, err := collectStructured(kiroStream(toolEvent("call_1", "get_weather", `{"city":"Paris"}`, true)), testSpec(t), nil)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if len(out.Tools) != 1 || out.Tools[0].Name != "get_weather" {
		t.Fatalf("tools = %+v", out.Tools)
	}
}

func TestStructuredOpenAINonStream(t *testing.T) {
	rec := httptest.NewRecorder()
	out := kiroOutput{Text: `{"a":1}`, OutputTokens: 5}
	structuredOpenAINonStream(rec, out, "m", nil)

	var resp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Choices[0].Message.Content != `{"a":1}` || resp.Choices[0].FinishReason != "stop" {
		t.Fatalf("response = %+v", resp)
	}
}

func TestStructuredOpenAIStreamReplaysJSON(t *testing.T) {
	rec := httptest.NewRecorder()
	out := kiroOutput{Text: `{"a":1}`, OutputTokens: 5}
	structuredOpenAIStream(rec, out, "m", true, nil)

	body := rec.Body.String()
	if !strings.Contains(body, `"content":"{\"a\":1}"`) {
		t.Fatalf("missing content chunk: %s", body)
	}
	if !strings.Contains(body, `"finish_reason":"stop"`) || !strings.Contains(body, "[DONE]") {
		t.Fatalf("missing finish/done: %s", body)
	}
	if !strings.Contains(body, `"usage"`) {
		t.Fatalf("missing usage: %s", body)
	}
}

func TestStructuredAnthropicStreamReplaysJSON(t *testing.T) {
	rec := httptest.NewRecorder()
	out := kiroOutput{Text: `{"a":1}`, Thinking: "think", Signature: "sig", OutputTokens: 5}
	structuredAnthropicStream(rec, out, "m", nil)

	body := rec.Body.String()
	for _, want := range []string{"thinking_delta", "signature_delta", `"text":"{\"a\":1}"`, `"stop_reason":"end_turn"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q in %s", want, body)
		}
	}
}

func TestStructuredGeminiStreamReplaysJSON(t *testing.T) {
	rec := httptest.NewRecorder()
	out := kiroOutput{Text: `{"a":1}`, OutputTokens: 5}
	structuredGeminiStream(rec, out, "m", nil)

	body := rec.Body.String()
	if !strings.Contains(body, `"text":"{\"a\":1}"`) || !strings.Contains(body, `"finishReason":"STOP"`) {
		t.Fatalf("body = %s", body)
	}
}
