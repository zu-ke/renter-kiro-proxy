package kiro

import (
	"encoding/json"
	"testing"
)

func TestAnthropicRequestSystemString(t *testing.T) {
	var req AnthropicRequest
	body := `{"model":"claude-haiku-5-5","system":"You are helpful.","messages":[{"role":"user","content":"hi"}]}`
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatal(err)
	}
	if req.System != "You are helpful." {
		t.Fatalf("system = %q", req.System)
	}
}

func TestAnthropicRequestSystemArray(t *testing.T) {
	var req AnthropicRequest
	body := `{
		"model":"claude-haiku-5-5",
		"system":[
			{"type":"text","text":"first","cache_control":{"type":"ephemeral"}},
			{"type":"text","text":"second"}
		],
		"messages":[{"role":"user","content":"hi"}]
	}`
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatal(err)
	}
	if req.System != "first\n\nsecond" {
		t.Fatalf("system = %q", req.System)
	}
	if len(req.Messages) != 1 || req.Messages[0].Role != "user" {
		t.Fatalf("messages = %+v", req.Messages)
	}
}

func TestAnthropicRequestSystemRoleMessageMerged(t *testing.T) {
	var req AnthropicRequest
	body := `{
		"model":"claude-haiku-5-5",
		"system":"base",
		"messages":[
			{"role":"user","content":"hello"},
			{"role":"system","content":[{"type":"text","text":"extra system"}]}
		]
	}`
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatal(err)
	}
	if req.System != "base\n\nextra system" {
		t.Fatalf("system = %q", req.System)
	}
	if len(req.Messages) != 1 || req.Messages[0].Role != "user" {
		t.Fatalf("messages = %+v", req.Messages)
	}
}

func TestAnthropicRequestRejectsInvalidSystem(t *testing.T) {
	var req AnthropicRequest
	if err := json.Unmarshal([]byte(`{"system":{"text":"bad"}}`), &req); err == nil {
		t.Fatal("expected invalid system error")
	}
}
