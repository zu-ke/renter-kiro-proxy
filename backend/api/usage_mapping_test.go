package api

import (
	"reflect"
	"testing"

	"renter-kiro-proxy/usage"
)

func testCacheEntry() *usage.Entry {
	return &usage.Entry{
		InputTokens:      100,
		OutputTokens:     50,
		CacheReadTokens:  900,
		CacheWriteTokens: 200,
	}
}

func TestAnthropicUsageSplitsCache(t *testing.T) {
	u := anthropicUsage(testCacheEntry(), true)
	want := map[string]int{
		"input_tokens":                100,
		"output_tokens":               50,
		"cache_read_input_tokens":     900,
		"cache_creation_input_tokens": 200,
	}
	if !reflect.DeepEqual(u, want) {
		t.Fatalf("usage = %#v, want %#v", u, want)
	}
	start := anthropicUsage(testCacheEntry(), false)
	if start["output_tokens"] != 0 || start["input_tokens"] != 100 {
		t.Fatalf("message_start usage = %#v", start)
	}
}

func TestOpenAIUsageIncludesCacheDetails(t *testing.T) {
	u := openAIUsage(testCacheEntry(), nil)
	if u["prompt_tokens"] != 1200 || u["completion_tokens"] != 50 || u["total_tokens"] != 1250 {
		t.Fatalf("usage = %#v", u)
	}
	details, ok := u["prompt_tokens_details"].(map[string]int)
	if !ok {
		t.Fatalf("prompt_tokens_details missing: %#v", u)
	}
	if details["cached_tokens"] != 900 || details["cache_write_tokens"] != 200 {
		t.Fatalf("details = %#v", details)
	}
}

func TestGeminiUsageIncludesCachedContent(t *testing.T) {
	u := geminiUsage(testCacheEntry(), nil)
	if u["promptTokenCount"] != 1200 || u["candidatesTokenCount"] != 50 || u["totalTokenCount"] != 1250 {
		t.Fatalf("usage = %#v", u)
	}
	if u["cachedContentTokenCount"] != 900 {
		t.Fatalf("cachedContentTokenCount = %d", u["cachedContentTokenCount"])
	}
}

func TestUsageHelpersHandleNilAndOut(t *testing.T) {
	a := anthropicUsage(nil, true)
	if a["input_tokens"] != 0 || a["output_tokens"] != 0 {
		t.Fatalf("nil anthropic usage = %#v", a)
	}
	out := &kiroOutput{InputTokens: 10, OutputTokens: 5, CacheReadTokens: 20, CacheWriteTokens: 30}
	u := openAIUsage(nil, out)
	if u["prompt_tokens"] != 60 || u["total_tokens"] != 65 {
		t.Fatalf("out openai usage = %#v", u)
	}
}
