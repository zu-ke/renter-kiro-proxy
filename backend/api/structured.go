package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"renter-kiro-proxy/kiro"
	"renter-kiro-proxy/structured"
	"renter-kiro-proxy/usage"
)

// collectStructured 收集完整上游输出并校验结构化结果。
// 如果模型选择了工具调用且没有文本，则跳过 JSON 校验（工具分支）。
func collectStructured(body io.Reader, spec *structured.Spec, entry *usage.Entry) (kiroOutput, error) {
	out := collectKiroOutput(body, entry)
	if strings.TrimSpace(out.Text) == "" {
		if len(out.Tools) > 0 {
			return out, nil
		}
		return out, fmt.Errorf("structured output: model returned no text")
	}
	data, err := structured.Normalize(out.Text)
	if err != nil {
		return out, fmt.Errorf("structured output: %w", err)
	}
	if err := spec.Validate(data); err != nil {
		return out, fmt.Errorf("structured output: %w", err)
	}
	out.Text = string(data)
	return out, nil
}

func anthropicToolBlocks(out kiroOutput) []interface{} {
	blocks := make([]interface{}, 0, len(out.Tools))
	for i, t := range out.Tools {
		id := t.ID
		if id == "" {
			id = fmt.Sprintf("toolu_%d", i+1)
		}
		input := strings.TrimSpace(t.Input)
		if input == "" || !json.Valid([]byte(input)) {
			input = "{}"
		}
		blocks = append(blocks, map[string]interface{}{
			"type":  "tool_use",
			"id":    id,
			"name":  t.Name,
			"input": json.RawMessage(input),
		})
	}
	return blocks
}

func openAIToolCalls(out kiroOutput) []map[string]interface{} {
	calls := make([]map[string]interface{}, 0, len(out.Tools))
	for i, t := range out.Tools {
		args := strings.TrimSpace(t.Input)
		if args == "" || !json.Valid([]byte(args)) {
			args = "{}"
		}
		id := t.ID
		if id == "" {
			id = fmt.Sprintf("call_%d", i+1)
		}
		calls = append(calls, map[string]interface{}{
			"id":   id,
			"type": "function",
			"function": map[string]string{
				"name":      t.Name,
				"arguments": args,
			},
		})
	}
	return calls
}

func geminiToolParts(out kiroOutput) []map[string]interface{} {
	parts := make([]map[string]interface{}, 0, len(out.Tools))
	for _, t := range out.Tools {
		parts = append(parts, map[string]interface{}{
			"functionCall": map[string]interface{}{
				"name": t.Name,
				"args": parseJSONObject(t.Input),
			},
		})
	}
	return parts
}

func structuredStopReason(out kiroOutput) (string, string) {
	if len(out.Tools) > 0 {
		return "tool_use", "tool_calls"
	}
	return "end_turn", "stop"
}

// structuredAnthropicNonStream 在 Anthropic 非流式响应中写入校验后的 JSON。
func structuredAnthropicNonStream(w http.ResponseWriter, out kiroOutput, model string, entry *usage.Entry) {
	content := make([]interface{}, 0, len(out.Redacted)+2+len(out.Tools))
	for _, data := range out.Redacted {
		content = append(content, map[string]string{"type": "redacted_thinking", "data": data})
	}
	if out.Thinking != "" {
		block := map[string]interface{}{"type": "thinking", "thinking": out.Thinking}
		if out.Signature != "" {
			block["signature"] = out.Signature
		}
		content = append(content, block)
	}
	if out.Text != "" {
		content = append(content, map[string]string{"type": "text", "text": out.Text})
	}
	content = append(content, anthropicToolBlocks(out)...)

	stop, _ := structuredStopReason(out)
	usageMap := map[string]int{"input_tokens": 0, "output_tokens": 0}
	if entry != nil {
		usageMap["input_tokens"] = entry.InputTokens
		usageMap["output_tokens"] = entry.OutputTokens
		if entry.CacheReadTokens > 0 {
			usageMap["cache_read_input_tokens"] = entry.CacheReadTokens
		}
		if entry.CacheWriteTokens > 0 {
			usageMap["cache_creation_input_tokens"] = entry.CacheWriteTokens
		}
	}
	writeJSONLogged(w, http.StatusOK, map[string]interface{}{
		"id":            "msg_kiro",
		"type":          "message",
		"role":          "assistant",
		"model":         model,
		"stop_reason":   stop,
		"stop_sequence": nil,
		"usage":         usageMap,
		"content":       content,
	}, entry)
}

// structuredAnthropicStream 先收集并校验，再按 Anthropic SSE 格式补发。
func structuredAnthropicStream(w http.ResponseWriter, out kiroOutput, model string, entry *usage.Entry) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	flusher, canFlush := w.(http.Flusher)
	flush := func() {
		if canFlush {
			flusher.Flush()
		}
	}
	emit := func(s string) {
		fmt.Fprint(w, s)
		if entry != nil {
			entry.AppendResponse(s)
		}
	}

	emit(kiro.AnthropicSSEStart(model))
	flush()

	index := 0
	for _, data := range out.Redacted {
		emit(kiro.AnthropicRedactedStart(index, data))
		emit(kiro.AnthropicBlockStop(index))
		index++
	}
	if out.Thinking != "" {
		emit(kiro.AnthropicThinkingStart(index, ""))
		emit(kiro.AnthropicThinkingDelta(index, out.Thinking))
		if out.Signature != "" {
			emit(kiro.AnthropicSignatureDelta(index, out.Signature))
		}
		emit(kiro.AnthropicBlockStop(index))
		index++
	}
	if out.Text != "" {
		emit(kiro.AnthropicTextStart(index))
		emit(kiro.AnthropicTextDelta(index, out.Text))
		emit(kiro.AnthropicBlockStop(index))
		index++
	}
	for _, t := range out.Tools {
		id := t.ID
		if id == "" {
			id = fmt.Sprintf("toolu_%d", index+1)
		}
		input := strings.TrimSpace(t.Input)
		if input == "" || !json.Valid([]byte(input)) {
			input = "{}"
		}
		emit(kiro.AnthropicToolStart(index, id, t.Name))
		emit(kiro.AnthropicInputDelta(index, input))
		emit(kiro.AnthropicBlockStop(index))
		index++
	}

	stop, _ := structuredStopReason(out)
	outputTokens := out.OutputTokens
	if outputTokens == 0 && entry != nil {
		outputTokens = entry.OutputTokens
	}
	emit(kiro.AnthropicSSEStop(stop, outputTokens))
	flush()
}

// structuredOpenAINonStream 在 OpenAI 非流式响应中写入校验后的 JSON。
func structuredOpenAINonStream(w http.ResponseWriter, out kiroOutput, model string, entry *usage.Entry) {
	calls := openAIToolCalls(out)
	message := map[string]interface{}{"role": "assistant"}
	if out.Text != "" || len(calls) == 0 {
		message["content"] = out.Text
	} else {
		message["content"] = nil
	}
	if out.Thinking != "" {
		message["reasoning_content"] = out.Thinking
	}
	if len(calls) > 0 {
		message["tool_calls"] = calls
	}
	_, finish := structuredStopReason(out)

	promptTokens := out.InputTokens + out.CacheReadTokens + out.CacheWriteTokens
	completionTokens := out.OutputTokens
	totalTokens := out.TotalTokens
	if totalTokens == 0 {
		totalTokens = promptTokens + completionTokens
	}
	usageMap := map[string]interface{}{
		"prompt_tokens":     promptTokens,
		"completion_tokens": completionTokens,
		"total_tokens":      totalTokens,
	}
	if out.CacheReadTokens > 0 {
		usageMap["prompt_tokens_details"] = map[string]int{"cached_tokens": out.CacheReadTokens}
	}

	writeJSONLogged(w, http.StatusOK, map[string]interface{}{
		"id":      fmt.Sprintf("chatcmpl-%d", time.Now().UnixNano()),
		"object":  "chat.completion",
		"created": time.Now().Unix(),
		"model":   model,
		"choices": []map[string]interface{}{{
			"index":         0,
			"message":       message,
			"finish_reason": finish,
			"logprobs":      nil,
		}},
		"usage": usageMap,
	}, entry)
}

// structuredOpenAIStream 先收集并校验，再按 OpenAI SSE 格式补发。
func structuredOpenAIStream(w http.ResponseWriter, out kiroOutput, model string, includeUsage bool, entry *usage.Entry) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	flusher, canFlush := w.(http.Flusher)
	flush := func() {
		if canFlush {
			flusher.Flush()
		}
	}
	id := fmt.Sprintf("chatcmpl-%d", time.Now().UnixNano())
	created := time.Now().Unix()
	send := func(payload map[string]interface{}) {
		b, _ := json.Marshal(payload)
		s := fmt.Sprintf("data: %s\n\n", b)
		fmt.Fprint(w, s)
		if entry != nil {
			entry.AppendResponse(s)
		}
		flush()
	}
	chunk := func(delta map[string]interface{}, finish interface{}) map[string]interface{} {
		return map[string]interface{}{
			"id":      id,
			"object":  "chat.completion.chunk",
			"created": created,
			"model":   model,
			"choices": []map[string]interface{}{{
				"index":         0,
				"delta":         delta,
				"finish_reason": finish,
			}},
		}
	}

	send(chunk(map[string]interface{}{"role": "assistant", "content": ""}, nil))
	if out.Thinking != "" {
		send(chunk(map[string]interface{}{"reasoning_content": out.Thinking}, nil))
	}
	if out.Text != "" {
		send(chunk(map[string]interface{}{"content": out.Text}, nil))
	}
	for i, call := range openAIToolCalls(out) {
		call["index"] = i
		send(chunk(map[string]interface{}{"tool_calls": []map[string]interface{}{call}}, nil))
	}
	_, finish := structuredStopReason(out)
	send(chunk(map[string]interface{}{}, finish))

	if includeUsage {
		promptTokens, completionTokens, totalTokens := 0, 0, 0
		if entry != nil {
			promptTokens = entry.InputTokens + entry.CacheReadTokens + entry.CacheWriteTokens
			completionTokens = entry.OutputTokens
			totalTokens = entry.TotalTokens
			if totalTokens == 0 {
				totalTokens = promptTokens + completionTokens
			}
		}
		send(map[string]interface{}{
			"id":      id,
			"object":  "chat.completion.chunk",
			"created": created,
			"model":   model,
			"choices": []interface{}{},
			"usage": map[string]int{
				"prompt_tokens":     promptTokens,
				"completion_tokens": completionTokens,
				"total_tokens":      totalTokens,
			},
		})
	}

	done := "data: [DONE]\n\n"
	fmt.Fprint(w, done)
	if entry != nil {
		entry.AppendResponse(done)
	}
	flush()
}

// structuredGeminiNonStream 在 Gemini 非流式响应中写入校验后的 JSON。
func structuredGeminiNonStream(w http.ResponseWriter, out kiroOutput, model string, entry *usage.Entry) {
	parts := make([]map[string]interface{}, 0, 2+len(out.Tools))
	if out.Thinking != "" {
		parts = append(parts, map[string]interface{}{"text": out.Thinking, "thought": true})
	}
	if out.Text != "" {
		parts = append(parts, map[string]interface{}{"text": out.Text})
	}
	parts = append(parts, geminiToolParts(out)...)
	prompt := out.InputTokens + out.CacheReadTokens + out.CacheWriteTokens
	writeJSONLogged(w, http.StatusOK,
		geminiResponse(model, parts, "STOP", geminiUsageWith(prompt, out.OutputTokens, out.TotalTokens)), entry)
}

// structuredGeminiStream 先收集并校验，再按 Gemini SSE 格式补发。
func structuredGeminiStream(w http.ResponseWriter, out kiroOutput, model string, entry *usage.Entry) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	flusher, canFlush := w.(http.Flusher)
	flush := func() {
		if canFlush {
			flusher.Flush()
		}
	}
	send := func(payload map[string]interface{}) {
		b, _ := json.Marshal(payload)
		s := fmt.Sprintf("data: %s\n\n", b)
		fmt.Fprint(w, s)
		if entry != nil {
			entry.AppendResponse(s)
		}
		flush()
	}

	fmt.Fprint(w, ": connected\n\n")
	flush()

	parts := make([]map[string]interface{}, 0, 2+len(out.Tools))
	if out.Thinking != "" {
		parts = append(parts, map[string]interface{}{"text": out.Thinking, "thought": true})
	}
	if out.Text != "" {
		parts = append(parts, map[string]interface{}{"text": out.Text})
	}
	parts = append(parts, geminiToolParts(out)...)
	prompt := out.InputTokens + out.CacheReadTokens + out.CacheWriteTokens
	send(geminiResponse(model, parts, "STOP", geminiUsageWith(prompt, out.OutputTokens, out.TotalTokens)))
}
