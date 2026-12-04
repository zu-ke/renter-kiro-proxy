package structured

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"renter-kiro-proxy/kiro"
)

func TestFromOpenAI(t *testing.T) {
	req := &kiro.OpenAIChatRequest{
		ResponseFormat: json.RawMessage(`{"type":"json_schema","json_schema":{"name":"place","strict":true,"schema":{"type":"object","properties":{"q7":{"type":"string"}},"required":["q7"]}}}`),
	}
	spec := FromOpenAI(req)
	if spec == nil || spec.Name != "place" || spec.ObjectOnly {
		t.Fatalf("spec = %+v", spec)
	}
	if err := spec.Validate([]byte(`{"q7":"x"}`)); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if err := spec.Validate([]byte(`{}`)); err == nil {
		t.Fatal("expected validation error")
	}

	obj := FromOpenAI(&kiro.OpenAIChatRequest{ResponseFormat: json.RawMessage(`{"type":"json_object"}`)})
	if obj == nil || !obj.ObjectOnly {
		t.Fatalf("json_object spec = %+v", obj)
	}
	if err := obj.Validate([]byte(`[]`)); err == nil {
		t.Fatal("json_object should reject arrays")
	}
}

func TestFromAnthropic(t *testing.T) {
	req := &kiro.AnthropicRequest{
		OutputFormat: &kiro.AnthropicOutputFormat{
			Type:   "json_schema",
			Name:   "answer",
			Schema: json.RawMessage(`{"type":"object","properties":{"answer":{"type":"string"}},"required":["answer"]}`),
		},
	}
	spec := FromAnthropic(req)
	if spec == nil || spec.Name != "answer" {
		t.Fatalf("spec = %+v", spec)
	}
	if err := spec.Validate([]byte(`{"answer":"ok"}`)); err != nil {
		t.Fatalf("validate: %v", err)
	}

	// output_config.format 作为兼容入口。
	req2 := &kiro.AnthropicRequest{
		OutputConfig: &kiro.AnthropicOutputConfig{
			Format: &kiro.AnthropicOutputFormat{
				Type:   "json_schema",
				Schema: json.RawMessage(`{"type":"object"}`),
			},
		},
	}
	if FromAnthropic(req2) == nil {
		t.Fatal("output_config.format not detected")
	}
}

func TestFromGeminiNormalizesTypes(t *testing.T) {
	req := &kiro.GeminiRequest{
		GenerationConfig: &kiro.GeminiGenerationConfig{
			ResponseMimeType: "application/json",
			ResponseSchema:   json.RawMessage(`{"type":"OBJECT","properties":{"name":{"type":"STRING"},"n":{"type":"INTEGER"}},"required":["name"]}`),
		},
	}
	spec := FromGemini(req)
	if spec == nil || spec.ObjectOnly {
		t.Fatalf("spec = %+v", spec)
	}
	if !bytes.Contains(spec.Schema, []byte(`"type":"object"`)) {
		t.Fatalf("schema types not normalized: %s", spec.Schema)
	}
	if err := spec.Validate([]byte(`{"name":"x","n":3}`)); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if err := spec.Validate([]byte(`{"n":3}`)); err == nil {
		t.Fatal("expected required error")
	}
}

func TestApplyInjectsInstruction(t *testing.T) {
	spec := &Spec{
		Name:   "place",
		Schema: json.RawMessage(`{"type":"object","properties":{"q7":{"type":"string"}},"required":["q7"]}`),
	}
	req := &kiro.AnthropicRequest{System: "Existing system prompt"}
	if err := spec.Apply(req); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if !strings.HasPrefix(req.System, "Existing system prompt") {
		t.Fatalf("system prefix lost: %q", req.System)
	}
	if !strings.Contains(req.System, "[Structured output contract]") || !strings.Contains(req.System, `"q7"`) {
		t.Fatalf("instruction missing: %q", req.System)
	}
}

func TestApplyRejectsInvalidSchema(t *testing.T) {
	spec := &Spec{Schema: json.RawMessage(`{"type":123}`)}
	err := spec.Apply(&kiro.AnthropicRequest{})
	if err == nil {
		t.Fatal("expected invalid schema error")
	}
}

func TestNormalize(t *testing.T) {
	cases := map[string]string{
		`{"a":1}`:                            `{"a":1}`,
		"```json\n{\"a\":1}\n```":            `{"a":1}`,
		"Here is the JSON: {\"a\":1} thanks": `{"a":1}`,
		`"{\"a\":1}"`:                        `{"a":1}`,
		"  \n[1,2,3]\n":                      `[1,2,3]`,
	}
	for in, want := range cases {
		got, err := Normalize(in)
		if err != nil {
			t.Fatalf("Normalize(%q): %v", in, err)
		}
		if string(got) != want {
			t.Fatalf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
	if _, err := Normalize("no json here"); err == nil {
		t.Fatal("expected error for text without JSON")
	}
}
