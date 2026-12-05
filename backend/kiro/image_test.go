package kiro

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func imageContent(mediaType, data string) json.RawMessage {
	b, _ := json.Marshal([]map[string]interface{}{
		{"type": "text", "text": "look at this"},
		{"type": "image", "source": map[string]string{
			"type":       "base64",
			"media_type": mediaType,
			"data":       data,
		}},
	})
	return b
}

func TestAnthropicImageToKiroImages(t *testing.T) {
	data := base64.StdEncoding.EncodeToString([]byte("fake png bytes"))
	req := &AnthropicRequest{
		Model: "claude-opus-5-5",
		Messages: []AnthropicMessage{{
			Role:    "user",
			Content: imageContent("image/png", data),
		}},
	}
	p := decodeKiroPayload(t, req)
	cur := p["conversationState"].(map[string]interface{})["currentMessage"].(map[string]interface{})["userInputMessage"].(map[string]interface{})
	images, ok := cur["images"].([]interface{})
	if !ok || len(images) != 1 {
		t.Fatalf("images = %#v", cur["images"])
	}
	img := images[0].(map[string]interface{})
	if img["format"] != "png" {
		t.Fatalf("format = %v", img["format"])
	}
	src := img["source"].(map[string]interface{})
	if src["bytes"] != data {
		t.Fatalf("bytes = %v", src["bytes"])
	}
	if cur["content"] != "look at this" {
		t.Fatalf("content = %v", cur["content"])
	}
}

func TestAnthropicImageOnlyMessageGetsPlaceholder(t *testing.T) {
	data := base64.StdEncoding.EncodeToString([]byte("fake jpeg"))
	content, _ := json.Marshal([]map[string]interface{}{{
		"type": "image",
		"source": map[string]string{
			"type":       "base64",
			"media_type": "image/jpeg",
			"data":       data,
		},
	}})
	req := &AnthropicRequest{
		Model:    "claude-opus-5-5",
		Messages: []AnthropicMessage{{Role: "user", Content: content}},
	}
	p := decodeKiroPayload(t, req)
	cur := p["conversationState"].(map[string]interface{})["currentMessage"].(map[string]interface{})["userInputMessage"].(map[string]interface{})
	if cur["content"] != "Please analyze the attached image." {
		t.Fatalf("content = %v", cur["content"])
	}
	img := cur["images"].([]interface{})[0].(map[string]interface{})
	if img["format"] != "jpeg" {
		t.Fatalf("format = %v", img["format"])
	}
}

func TestAnthropicHistoryImagePreserved(t *testing.T) {
	data := base64.StdEncoding.EncodeToString([]byte("history png"))
	req := &AnthropicRequest{
		Model: "claude-opus-5-5",
		Messages: []AnthropicMessage{
			{Role: "user", Content: imageContent("image/png", data)},
			{Role: "user", Content: json.RawMessage(`"next"`)},
		},
	}
	p := decodeKiroPayload(t, req)
	history := p["conversationState"].(map[string]interface{})["history"].([]interface{})
	if len(history) != 1 {
		t.Fatalf("history len = %d", len(history))
	}
	user := history[0].(map[string]interface{})["userInputMessage"].(map[string]interface{})
	images, ok := user["images"].([]interface{})
	if !ok || len(images) != 1 {
		t.Fatalf("history images = %#v", user["images"])
	}
}

func TestAnthropicImageURLRejected(t *testing.T) {
	content, _ := json.Marshal([]map[string]interface{}{{
		"type": "image",
		"source": map[string]string{
			"type": "url",
			"url":  "https://example.com/a.png",
		},
	}})
	req := &AnthropicRequest{
		Model:    "claude-opus-5-5",
		Messages: []AnthropicMessage{{Role: "user", Content: content}},
	}
	_, err := ToKiroPayload(req, "")
	if err == nil || !strings.Contains(err.Error(), "URL") {
		t.Fatalf("err = %v", err)
	}
}
