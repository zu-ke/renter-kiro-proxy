package cache

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"renter-kiro-proxy/kiro"
	"renter-kiro-proxy/usage"
)

func textMessage(role, text string) kiro.AnthropicMessage {
	b, _ := json.Marshal(text)
	return kiro.AnthropicMessage{Role: role, Content: b}
}

func testRequest(system string, messages ...kiro.AnthropicMessage) *kiro.AnthropicRequest {
	return &kiro.AnthropicRequest{Model: "claude-opus-5-5", System: system, Messages: messages}
}

func TestEstimateFirstRequestWritesPrefix(t *testing.T) {
	system := strings.Repeat("stable system prompt ", 300)
	req := testRequest(system, textMessage("user", "hello"))
	e := NewEstimator(time.Minute, 1024)
	prefix, all := buildBlocks(req)
	total := sumTokens(all)
	entry := &usage.Entry{InputTokens: total}

	res := e.Estimate(req, "acc-1", req.Model, entry)
	if res.Read != 0 {
		t.Fatalf("first request read = %d, want 0", res.Read)
	}
	if res.Write == 0 {
		t.Fatal("first request should write the stable prefix")
	}
	if got := entry.InputTokens + entry.CacheReadTokens + entry.CacheWriteTokens; got != total {
		t.Fatalf("input split = %d, want total %d", got, total)
	}
	if !entry.CacheEstimated || entry.CacheReported {
		t.Fatalf("cache flags = estimated:%v reported:%v", entry.CacheEstimated, entry.CacheReported)
	}
	if prefixTokens := sumTokens(prefix); entry.CacheWriteTokens != prefixTokens {
		t.Fatalf("write = %d, want prefix %d", entry.CacheWriteTokens, prefixTokens)
	}
}

func TestEstimateRepeatedRequestReadsPrefix(t *testing.T) {
	system := strings.Repeat("stable system prompt ", 300)
	req := testRequest(system, textMessage("user", "hello"))
	e := NewEstimator(time.Minute, 1024)

	_, all := buildBlocks(req)
	first := &usage.Entry{InputTokens: sumTokens(all)}
	e.Estimate(req, "acc-1", req.Model, first)

	second := &usage.Entry{InputTokens: sumTokens(all)}
	res := e.Estimate(req, "acc-1", req.Model, second)
	if res.Read == 0 {
		t.Fatal("repeated request should read cached prefix")
	}
	if res.Write != 0 {
		t.Fatalf("repeated request write = %d, want 0", res.Write)
	}
	if second.CacheReadTokens != first.CacheWriteTokens {
		t.Fatalf("read = %d, want previous write %d", second.CacheReadTokens, first.CacheWriteTokens)
	}
}

func TestEstimateNewPrefixDoesNotRead(t *testing.T) {
	e := NewEstimator(time.Minute, 1024)
	first := testRequest(strings.Repeat("prompt A ", 800), textMessage("user", "hello"))
	_, all := buildBlocks(first)
	e.Estimate(first, "acc-1", first.Model, &usage.Entry{InputTokens: sumTokens(all)})

	second := testRequest(strings.Repeat("prompt B ", 800), textMessage("user", "hello"))
	_, all2 := buildBlocks(second)
	entry := &usage.Entry{InputTokens: sumTokens(all2)}
	res := e.Estimate(second, "acc-1", second.Model, entry)
	if res.Read != 0 {
		t.Fatalf("changed prefix read = %d, want 0", res.Read)
	}
	if res.Write == 0 {
		t.Fatal("changed prefix should be written")
	}
}

func TestEstimateMultiTurnReadsThroughHistory(t *testing.T) {
	system := strings.Repeat("stable system prompt ", 300)
	assistant := strings.Repeat("assistant answer ", 300)
	e := NewEstimator(time.Minute, 1024)
	first := testRequest(system, textMessage("user", "first question"))
	_, all := buildBlocks(first)
	e.Estimate(first, "acc-1", first.Model, &usage.Entry{InputTokens: sumTokens(all)})

	second := testRequest(system,
		textMessage("user", "first question"),
		textMessage("assistant", assistant),
		textMessage("user", "second question"),
	)
	_, all2 := buildBlocks(second)
	entry := &usage.Entry{InputTokens: sumTokens(all2)}
	res := e.Estimate(second, "acc-1", second.Model, entry)
	if res.Read == 0 {
		t.Fatal("multi-turn request should read prior history")
	}
	if entry.CacheWriteTokens == 0 {
		t.Fatal("new assistant turn should be written to cache")
	}
	if got := entry.InputTokens + entry.CacheReadTokens + entry.CacheWriteTokens; got != sumTokens(all2) {
		t.Fatalf("input split = %d, want total %d", got, sumTokens(all2))
	}
}

func TestEstimateExpiresAfterTTL(t *testing.T) {
	system := strings.Repeat("stable system prompt ", 300)
	req := testRequest(system, textMessage("user", "hello"))
	e := NewEstimator(20*time.Millisecond, 1024)
	_, all := buildBlocks(req)
	e.Estimate(req, "acc-1", req.Model, &usage.Entry{InputTokens: sumTokens(all)})
	time.Sleep(40 * time.Millisecond)

	entry := &usage.Entry{InputTokens: sumTokens(all)}
	res := e.Estimate(req, "acc-1", req.Model, entry)
	if res.Read != 0 {
		t.Fatalf("expired prefix read = %d, want 0", res.Read)
	}
}

func TestEstimateKeepsUpstreamReportedCache(t *testing.T) {
	system := strings.Repeat("stable system prompt ", 300)
	req := testRequest(system, textMessage("user", "hello"))
	e := NewEstimator(time.Minute, 1024)
	_, all := buildBlocks(req)
	entry := &usage.Entry{InputTokens: sumTokens(all)}
	entry.SetCacheUsage(7, 8, true)
	input := entry.InputTokens

	e.Estimate(req, "acc-1", req.Model, entry)
	if entry.CacheReadTokens != 7 || entry.CacheWriteTokens != 8 {
		t.Fatalf("reported cache overwritten: read=%d write=%d", entry.CacheReadTokens, entry.CacheWriteTokens)
	}
	if entry.InputTokens != input {
		t.Fatalf("input changed from %d to %d", input, entry.InputTokens)
	}
	if !entry.CacheReported || entry.CacheEstimated {
		t.Fatalf("cache flags = reported:%v estimated:%v", entry.CacheReported, entry.CacheEstimated)
	}
}

func TestEstimateSkipsSmallPrefix(t *testing.T) {
	req := testRequest("short", textMessage("user", "hi"))
	e := NewEstimator(time.Minute, 1024)
	_, all := buildBlocks(req)
	entry := &usage.Entry{InputTokens: sumTokens(all)}
	res := e.Estimate(req, "acc-1", req.Model, entry)
	if res.Read != 0 || res.Write != 0 {
		t.Fatalf("small prefix cache = read:%d write:%d, want 0/0", res.Read, res.Write)
	}
	if entry.CacheEstimated {
		t.Fatal("small prefix should not be marked estimated")
	}
}

func TestEstimateReadsAcrossContentEncodings(t *testing.T) {
	system := strings.Repeat("stable system prompt ", 300)
	e := NewEstimator(time.Minute, 1024)
	first := testRequest(system, textMessage("user", "same content"))
	_, all := buildBlocks(first)
	e.Estimate(first, "acc-1", first.Model, &usage.Entry{InputTokens: sumTokens(all)})

	blockContent, _ := json.Marshal([]map[string]string{{"type": "text", "text": "same content"}})
	second := testRequest(system, kiro.AnthropicMessage{Role: "user", Content: blockContent})
	_, all2 := buildBlocks(second)
	entry := &usage.Entry{InputTokens: sumTokens(all2)}
	res := e.Estimate(second, "acc-1", second.Model, entry)
	if res.Read == 0 {
		t.Fatal("same text in a different content encoding should hit the same prefix")
	}
}

func TestEstimateImageUsesBoundedTokens(t *testing.T) {
	data := strings.Repeat("A", 200000)
	content, _ := json.Marshal([]map[string]interface{}{{
		"type": "image",
		"source": map[string]string{
			"type":       "base64",
			"media_type": "image/png",
			"data":       data,
		},
	}})
	req := testRequest("", kiro.AnthropicMessage{Role: "user", Content: content})
	_, all := buildBlocks(req)
	total := sumTokens(all)
	if total > 2000 {
		t.Fatalf("image block counted as %d tokens, want bounded estimate", total)
	}
	if total < 1000 {
		t.Fatalf("image block counted as %d tokens, want around 1200", total)
	}
}
