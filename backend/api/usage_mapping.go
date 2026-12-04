package api

import "renter-kiro-proxy/usage"

// anthropicUsage 输出 Anthropic 语义的 usage：
// input_tokens 是未命中缓存的部分，cache_read/cache_creation 单独列出。
func anthropicUsage(entry *usage.Entry, includeOutput bool) map[string]int {
	m := map[string]int{"input_tokens": 0, "output_tokens": 0}
	if entry == nil {
		return m
	}
	m["input_tokens"] = entry.UncachedInputTokens()
	if includeOutput {
		m["output_tokens"] = entry.OutputTokens
	}
	if entry.CacheReadTokens > 0 {
		m["cache_read_input_tokens"] = entry.CacheReadTokens
	}
	if entry.CacheWriteTokens > 0 {
		m["cache_creation_input_tokens"] = entry.CacheWriteTokens
	}
	return m
}

// openAIUsage 输出 OpenAI 语义的 usage：
// prompt_tokens 包含缓存读/写，缓存明细放在 prompt_tokens_details。
func openAIUsage(entry *usage.Entry, out *kiroOutput) map[string]interface{} {
	prompt, completion, total := 0, 0, 0
	cacheRead, cacheWrite := 0, 0
	if entry != nil {
		prompt = entry.TotalInputTokens()
		completion = entry.OutputTokens
		total = entry.TotalTokens
		cacheRead = entry.CacheReadTokens
		cacheWrite = entry.CacheWriteTokens
	} else if out != nil {
		cacheRead = out.CacheReadTokens
		cacheWrite = out.CacheWriteTokens
		prompt = out.InputTokens + cacheRead + cacheWrite
		completion = out.OutputTokens
		total = out.TotalTokens
	}
	if total == 0 {
		total = prompt + completion
	}
	m := map[string]interface{}{
		"prompt_tokens":     prompt,
		"completion_tokens": completion,
		"total_tokens":      total,
	}
	details := map[string]int{}
	if cacheRead > 0 {
		details["cached_tokens"] = cacheRead
	}
	if cacheWrite > 0 {
		details["cache_write_tokens"] = cacheWrite
	}
	if len(details) > 0 {
		m["prompt_tokens_details"] = details
	}
	return m
}

// geminiUsage 输出 Gemini usageMetadata；缓存读放在 cachedContentTokenCount。
func geminiUsage(entry *usage.Entry, out *kiroOutput) map[string]int {
	prompt, completion, total, cacheRead := 0, 0, 0, 0
	if entry != nil {
		prompt = entry.TotalInputTokens()
		completion = entry.OutputTokens
		total = entry.TotalTokens
		cacheRead = entry.CacheReadTokens
	} else if out != nil {
		cacheRead = out.CacheReadTokens
		prompt = out.InputTokens + out.CacheReadTokens + out.CacheWriteTokens
		completion = out.OutputTokens
		total = out.TotalTokens
	}
	if total == 0 {
		total = prompt + completion
	}
	m := map[string]int{
		"promptTokenCount":     prompt,
		"candidatesTokenCount": completion,
		"totalTokenCount":      total,
	}
	if cacheRead > 0 {
		m["cachedContentTokenCount"] = cacheRead
	}
	return m
}
