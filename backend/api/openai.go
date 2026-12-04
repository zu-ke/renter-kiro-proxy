package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"renter-kiro-proxy/kiro"
	"renter-kiro-proxy/structured"
	"renter-kiro-proxy/usage"
)

func writeOpenAIError(w http.ResponseWriter, status int, message string) {
	typ := "invalid_request_error"
	switch {
	case status == http.StatusUnauthorized:
		typ = "authentication_error"
	case status == http.StatusNotFound:
		typ = "not_found_error"
	case status == http.StatusTooManyRequests:
		typ = "rate_limit_error"
	case status >= 500:
		typ = "server_error"
	}
	writeJSON(w, status, map[string]interface{}{
		"error": map[string]interface{}{
			"message": message,
			"type":    typ,
			"param":   nil,
			"code":    nil,
		},
	})
}

// handleChatCompletions handles POST /v1/chat/completions (OpenAI-compatible).
func (s *Server) handleChatCompletions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	entry := usage.NewEntry("openai", "/v1/chat/completions", "", false, s.logs.BodyLimit())
	status := http.StatusOK
	errMsg := ""
	defer func() {
		entry.Finish(status, errMsg)
		s.logs.Add(entry)
	}()

	body, err := io.ReadAll(io.LimitReader(r.Body, 32*1024*1024))
	if err != nil {
		status = http.StatusBadRequest
		errMsg = "failed to read request body"
		writeOpenAIError(w, status, errMsg)
		return
	}
	entry.SetRequest(body)
	entry.SetInputEstimate(body)
	if !utf8.Valid(body) {
		status = http.StatusBadRequest
		errMsg = "request body is not valid UTF-8"
		writeOpenAIError(w, status, errMsg)
		return
	}

	var req kiro.OpenAIChatRequest
	if err := json.Unmarshal(body, &req); err != nil {
		status = http.StatusBadRequest
		errMsg = fmt.Sprintf("invalid JSON: %v", err)
		writeOpenAIError(w, status, errMsg)
		return
	}
	entry.Model = req.Model
	entry.Stream = req.Stream

	spec := structured.FromOpenAI(&req)
	conv, err := kiro.OpenAIToAnthropic(&req)
	if err != nil {
		status = http.StatusBadRequest
		errMsg = err.Error()
		writeOpenAIError(w, status, errMsg)
		return
	}
	if spec != nil {
		entry.Structured = true
		if err := spec.Apply(conv); err != nil {
			status = http.StatusBadRequest
			errMsg = err.Error()
			entry.StructuredError = errMsg
			writeOpenAIError(w, status, errMsg)
			return
		}
	}

	resp, err := s.prepareAndSend(r.Context(), conv, entry)
	if err != nil {
		if se, ok := err.(*statusError); ok {
			status = se.status
			errMsg = se.msg
			writeOpenAIError(w, se.status, se.msg)
			return
		}
		status = http.StatusServiceUnavailable
		errMsg = err.Error()
		writeOpenAIError(w, status, err.Error())
		return
	}
	defer resp.Body.Close()

	includeUsage := req.StreamOptions != nil && req.StreamOptions.IncludeUsage
	if spec != nil {
		out, serr := collectStructured(resp.Body, spec, entry)
		if serr != nil {
			status = http.StatusUnprocessableEntity
			errMsg = serr.Error()
			entry.StructuredError = errMsg
			writeOpenAIError(w, status, errMsg)
			return
		}
		entry.StructuredValid = true
		if req.Stream {
			structuredOpenAIStream(w, out, req.Model, includeUsage, entry)
		} else {
			structuredOpenAINonStream(w, out, req.Model, entry)
		}
		return
	}

	if req.Stream {
		openAIStreamResponse(w, resp.Body, req.Model, includeUsage, entry)
		return
	}
	openAINonStreamResponse(w, resp.Body, req.Model, entry)
}

func openAIUsage() map[string]int {
	return map[string]int{"prompt_tokens": 0, "completion_tokens": 0, "total_tokens": 0}
}

// openAINonStreamResponse collects Kiro output and emits an OpenAI chat.completion.
func openAINonStreamResponse(w http.ResponseWriter, body io.Reader, model string, entry *usage.Entry) {
	out := collectKiroOutput(body, entry)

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

	finish := "stop"
	if len(calls) > 0 {
		finish = "tool_calls"
	}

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

// openAIStreamResponse converts Kiro events into OpenAI SSE chunks.
func openAIStreamResponse(w http.ResponseWriter, body io.Reader, model string, includeUsage bool, entry *usage.Entry) {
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

	var acc toolAcc
	var outBuf strings.Builder
	toolIndex := 0
	sawTool := false

	flushTool := func() {
		if !acc.active {
			return
		}
		args := strings.TrimSpace(acc.input.String())
		if args == "" || !json.Valid([]byte(args)) {
			args = "{}"
		}
		callID := acc.id
		if callID == "" {
			callID = fmt.Sprintf("call_%d", toolIndex+1)
		}
		send(chunk(map[string]interface{}{
			"tool_calls": []map[string]interface{}{{
				"index": toolIndex,
				"id":    callID,
				"type":  "function",
				"function": map[string]string{
					"name":      acc.name,
					"arguments": args,
				},
			}},
		}, nil))
		toolIndex++
		sawTool = true
		acc = toolAcc{}
	}

	readKiroEvents(body, func(ev *kiro.KiroEvent) {
		switch ev.Type {
		case "reasoning":
			if ev.Thinking == "" {
				return
			}
			if entry != nil {
				entry.MarkFirstToken()
			}
			if acc.active {
				flushTool()
			}
			send(chunk(map[string]interface{}{"reasoning_content": ev.Thinking}, nil))
			outBuf.WriteString(ev.Thinking)
		case "usage":
			if entry != nil {
				entry.SetUsage(ev.InputTokens, ev.OutputTokens, ev.CacheReadTokens, ev.CacheWriteTokens, ev.TotalTokens)
				entry.SetCredits(ev.Credits)
			}
		case "delta":
			if ev.Content == "" {
				return
			}
			if entry != nil {
				entry.MarkFirstToken()
			}
			if acc.active {
				flushTool()
			}
			send(chunk(map[string]interface{}{"content": ev.Content}, nil))
			outBuf.WriteString(ev.Content)
		case "toolUse":
			if ev.ToolUseID != "" && acc.active && ev.ToolUseID != acc.id {
				flushTool()
			}
			if !acc.active {
				acc.active = true
				acc.id = ev.ToolUseID
			}
			if ev.ToolName != "" {
				acc.name = ev.ToolName
			}
			if ev.ToolInput != "" {
				acc.input.WriteString(ev.ToolInput)
				outBuf.WriteString(ev.ToolInput)
			}
			if ev.ToolStop {
				flushTool()
			}
		}
	})
	flushTool()

	if entry != nil {
		entry.MarkBodyEnd()
		entry.SetOutputEstimate(outBuf.String())
	}
	finish := "stop"
	if sawTool {
		finish = "tool_calls"
	}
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
