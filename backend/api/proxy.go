package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"kiro-proxy/kiro"
)

// builtinModels 是模型目录不可用时的兜底列表（Kiro SKU）。
var builtinModels = []kiro.CatalogModel{
	{ID: "claude-opus-5.5"},
	{ID: "claude-sonnet-5.5"},
	{ID: "claude-haiku-5.5"},
	{ID: "claude-opus-4.7"},
	{ID: "claude-sonnet-4.6"},
	{ID: "claude-haiku-4.5"},
}

// handleMessages handles POST /v1/messages (Anthropic-compatible).
func (s *Server) handleMessages(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAnthropicError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, 32*1024*1024))
	if err != nil {
		writeAnthropicError(w, http.StatusBadRequest, "failed to read request body")
		return
	}
	if !utf8.Valid(body) {
		writeAnthropicError(w, http.StatusBadRequest, "request body is not valid UTF-8; make sure your client sends UTF-8 encoded JSON")
		return
	}

	var req kiro.AnthropicRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeAnthropicError(w, http.StatusBadRequest, fmt.Sprintf("invalid JSON: %v", err))
		return
	}
	if len(req.Messages) == 0 {
		writeAnthropicError(w, http.StatusBadRequest, "messages array is required")
		return
	}

	modelID := kiro.KiroModelID(req.Model)
	if !s.store.isAllowed(modelID) {
		writeAnthropicError(w, http.StatusBadRequest, fmt.Sprintf("model %q is not enabled on this proxy", req.Model))
		return
	}

	profileArn := s.pool.PickProfileArn()

	payload, err := kiro.ToKiroPayload(&req, profileArn)
	if err != nil {
		writeAnthropicError(w, http.StatusBadRequest, fmt.Sprintf("failed to build kiro payload: %v", err))
		return
	}

	resp, err := s.pool.SendRequest(r.Context(), payload)
	if err != nil {
		writeAnthropicError(w, http.StatusServiceUnavailable, fmt.Sprintf("upstream error: %v", err))
		return
	}
	defer resp.Body.Close()

	if req.Stream {
		streamResponse(w, resp.Body, req.Model)
	} else {
		nonStreamResponse(w, resp.Body, req.Model)
	}
}

// toolAcc 累积一条工具调用的流式输入。
type toolAcc struct {
	active bool
	id     string
	name   string
	input  strings.Builder
}

// streamResponse converts Kiro's event stream into Anthropic SSE format.
func streamResponse(w http.ResponseWriter, body io.Reader, model string) {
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

	fmt.Fprint(w, kiro.AnthropicSSEStart(model))
	flush()

	index := 0
	textOpen := false
	sawTool := false
	var acc toolAcc

	flushTool := func() {
		if !acc.active {
			return
		}
		if textOpen {
			fmt.Fprint(w, kiro.AnthropicBlockStop(index))
			index++
			textOpen = false
		}
		id := acc.id
		if id == "" {
			id = fmt.Sprintf("toolu_%d", time.Now().UnixNano())
		}
		fmt.Fprint(w, kiro.AnthropicToolStart(index, id, acc.name))
		input := acc.input.String()
		if strings.TrimSpace(input) == "" {
			input = "{}"
		}
		fmt.Fprint(w, kiro.AnthropicInputDelta(index, input))
		fmt.Fprint(w, kiro.AnthropicBlockStop(index))
		index++
		sawTool = true
		flush()
		acc = toolAcc{}
	}

	for {
		msg, err := kiro.ReadEventMessage(body)
		if err != nil {
			break
		}
		event, err := kiro.ParseKiroEvent(msg)
		if err != nil || event == nil {
			continue
		}
		if event.Done {
			break
		}
		switch event.Type {
		case "delta":
			if event.Content == "" {
				continue
			}
			if !textOpen {
				fmt.Fprint(w, kiro.AnthropicTextStart(index))
				textOpen = true
			}
			fmt.Fprint(w, kiro.AnthropicTextDelta(index, event.Content))
			flush()
		case "toolUse":
			if event.ToolUseID != "" && acc.active && event.ToolUseID != acc.id {
				flushTool()
			}
			if !acc.active {
				acc.active = true
				acc.id = event.ToolUseID
			}
			if event.ToolName != "" {
				acc.name = event.ToolName
			}
			if event.ToolInput != "" {
				acc.input.WriteString(event.ToolInput)
			}
			if event.ToolStop {
				flushTool()
			}
		}
	}
	flushTool()

	if textOpen {
		fmt.Fprint(w, kiro.AnthropicBlockStop(index))
		textOpen = false
	}

	stop := "end_turn"
	if sawTool {
		stop = "tool_use"
	}
	fmt.Fprint(w, kiro.AnthropicSSEStop(stop))
	flush()
}

// nonStreamResponse collects all tokens and returns a full Anthropic response.
func nonStreamResponse(w http.ResponseWriter, body io.Reader, model string) {
	var sb strings.Builder
	var tools []map[string]interface{}
	var acc toolAcc

	flushTool := func() {
		if !acc.active {
			return
		}
		id := acc.id
		if id == "" {
			id = fmt.Sprintf("toolu_%d", time.Now().UnixNano())
		}
		input := acc.input.String()
		raw := json.RawMessage(input)
		if !json.Valid(raw) {
			raw = json.RawMessage(`{}`)
		}
		tools = append(tools, map[string]interface{}{
			"type":  "tool_use",
			"id":    id,
			"name":  acc.name,
			"input": raw,
		})
		acc = toolAcc{}
	}

	for {
		msg, err := kiro.ReadEventMessage(body)
		if err != nil {
			break
		}
		event, err := kiro.ParseKiroEvent(msg)
		if err != nil || event == nil {
			continue
		}
		if event.Done {
			break
		}
		switch event.Type {
		case "delta":
			sb.WriteString(event.Content)
		case "toolUse":
			if event.ToolUseID != "" && acc.active && event.ToolUseID != acc.id {
				flushTool()
			}
			if !acc.active {
				acc.active = true
				acc.id = event.ToolUseID
			}
			if event.ToolName != "" {
				acc.name = event.ToolName
			}
			if event.ToolInput != "" {
				acc.input.WriteString(event.ToolInput)
			}
			if event.ToolStop {
				flushTool()
			}
		}
	}
	flushTool()

	content := make([]interface{}, 0, 1+len(tools))
	if sb.Len() > 0 {
		content = append(content, map[string]string{"type": "text", "text": sb.String()})
	}
	for _, t := range tools {
		content = append(content, t)
	}

	stopReason := "end_turn"
	if len(tools) > 0 {
		stopReason = "tool_use"
	}

	resp := map[string]interface{}{
		"id":            "msg_kiro",
		"type":          "message",
		"role":          "assistant",
		"model":         model,
		"stop_reason":   stopReason,
		"stop_sequence": nil,
		"usage": map[string]int{
			"input_tokens":  0,
			"output_tokens": 0,
		},
		"content": content,
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleCountTokens estimates input tokens (Anthropic /v1/messages/count_tokens).
func (s *Server) handleCountTokens(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAnthropicError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 32*1024*1024))
	if err != nil {
		writeAnthropicError(w, http.StatusBadRequest, "failed to read request body")
		return
	}
	var probe interface{}
	if err := json.Unmarshal(body, &probe); err != nil {
		writeAnthropicError(w, http.StatusBadRequest, fmt.Sprintf("invalid JSON: %v", err))
		return
	}
	// 粗略估算：约 4 字节 ≈ 1 token
	tokens := len(body)/4 + 1
	writeJSON(w, http.StatusOK, map[string]int{"input_tokens": tokens})
}

// enabledCatalog 返回白名单过滤后的模型目录（目录为空时用内置兜底）。
func (s *Server) enabledCatalog() []kiro.CatalogModel {
	catalog, _, restricted, enabled, _ := s.store.view()
	if len(catalog) == 0 {
		catalog = builtinModels
	}
	if !restricted {
		return catalog
	}
	out := make([]kiro.CatalogModel, 0, len(catalog))
	for _, m := range catalog {
		if enabled[m.ID] {
			out = append(out, m)
		}
	}
	return out
}

// handleModels handles GET /v1/models.
func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAnthropicError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	// 目录为空（刚启动）或过期时按需刷新，最多等待 8 秒
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	s.store.ensureFresh(ctx, s.catalogCreds)
	cancel()

	catalog := s.enabledCatalog()
	models := make([]map[string]interface{}, 0, len(catalog))
	for _, m := range catalog {
		models = append(models, map[string]interface{}{
			"id":               kiro.AnthropicModelID(m.ID),
			"object":           "model",
			"created":          1700000000,
			"owned_by":         "kiro",
			"kiro_id":          m.ID,
			"max_input_tokens": m.MaxInputTokens,
			"max_output_tokens": m.MaxOutputTokens,
		})
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"object": "list",
		"data":   models,
	})
}
