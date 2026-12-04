package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"kiro-proxy/kiro"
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

	body, err := io.ReadAll(io.LimitReader(r.Body, 32*1024*1024))
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "failed to read request body")
		return
	}
	if !utf8.Valid(body) {
		writeOpenAIError(w, http.StatusBadRequest, "request body is not valid UTF-8")
		return
	}

	var req kiro.OpenAIChatRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeOpenAIError(w, http.StatusBadRequest, fmt.Sprintf("invalid JSON: %v", err))
		return
	}

	conv, err := kiro.OpenAIToAnthropic(&req)
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, err.Error())
		return
	}

	resp, err := s.prepareAndSend(r.Context(), conv)
	if err != nil {
		if se, ok := err.(*statusError); ok {
			writeOpenAIError(w, se.status, se.msg)
			return
		}
		writeOpenAIError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	defer resp.Body.Close()

	if req.Stream {
		includeUsage := req.StreamOptions != nil && req.StreamOptions.IncludeUsage
		openAIStreamResponse(w, resp.Body, req.Model, includeUsage)
		return
	}
	openAINonStreamResponse(w, resp.Body, req.Model)
}

func openAIUsage() map[string]int {
	return map[string]int{"prompt_tokens": 0, "completion_tokens": 0, "total_tokens": 0}
}

// openAINonStreamResponse collects Kiro output and emits an OpenAI chat.completion.
func openAINonStreamResponse(w http.ResponseWriter, body io.Reader, model string) {
	out := collectKiroOutput(body)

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

	writeJSON(w, http.StatusOK, map[string]interface{}{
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
		"usage": openAIUsage(),
	})
}

// openAIStreamResponse converts Kiro events into OpenAI SSE chunks.
func openAIStreamResponse(w http.ResponseWriter, body io.Reader, model string, includeUsage bool) {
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
		fmt.Fprintf(w, "data: %s\n\n", b)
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
			if acc.active {
				flushTool()
			}
			send(chunk(map[string]interface{}{"reasoning_content": ev.Thinking}, nil))
		case "delta":
			if ev.Content == "" {
				return
			}
			if acc.active {
				flushTool()
			}
			send(chunk(map[string]interface{}{"content": ev.Content}, nil))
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
			}
			if ev.ToolStop {
				flushTool()
			}
		}
	})
	flushTool()

	finish := "stop"
	if sawTool {
		finish = "tool_calls"
	}
	send(chunk(map[string]interface{}{}, finish))

	if includeUsage {
		send(map[string]interface{}{
			"id":      id,
			"object":  "chat.completion.chunk",
			"created": created,
			"model":   model,
			"choices": []interface{}{},
			"usage":   openAIUsage(),
		})
	}

	fmt.Fprint(w, "data: [DONE]\n\n")
	flush()
}
