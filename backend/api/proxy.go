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

	resp, err := s.prepareAndSend(r.Context(), &req)
	if err != nil {
		if se, ok := err.(*statusError); ok {
			writeAnthropicError(w, se.status, se.msg)
			return
		}
		writeAnthropicError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	defer resp.Body.Close()

	if req.Stream {
		streamResponse(w, resp.Body, req.Model)
	} else {
		nonStreamResponse(w, resp.Body, req.Model)
	}
}

// statusError 表示可以直接映射为 HTTP 状态码的请求错误。
type statusError struct {
	status int
	msg    string
}

func (e *statusError) Error() string { return e.msg }

// prepareAndSend 校验模型白名单、构造 Kiro payload 并发送请求。
func (s *Server) prepareAndSend(ctx context.Context, req *kiro.AnthropicRequest) (*http.Response, error) {
	if len(req.Messages) == 0 {
		return nil, &statusError{http.StatusBadRequest, "messages array is required"}
	}

	modelID := kiro.KiroModelID(req.Model)
	if !s.store.isAllowed(modelID) {
		return nil, &statusError{http.StatusBadRequest, fmt.Sprintf("model %q is not enabled on this proxy", req.Model)}
	}

	payload, err := kiro.ToKiroPayload(req, s.pool.PickProfileArn())
	if err != nil {
		return nil, &statusError{http.StatusBadRequest, fmt.Sprintf("failed to build kiro payload: %v", err)}
	}

	resp, err := s.pool.SendRequest(ctx, payload)
	if err != nil {
		return nil, &statusError{http.StatusServiceUnavailable, fmt.Sprintf("upstream error: %v", err)}
	}
	return resp, nil
}

func timeoutContext(r *http.Request, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), d)
}

// readKiroEvents 读取上游事件流，忽略解析失败的事件，结束或出错时返回。
func readKiroEvents(body io.Reader, handle func(*kiro.KiroEvent)) {
	for {
		msg, err := kiro.ReadEventMessage(body)
		if err != nil {
			return
		}
		event, err := kiro.ParseKiroEvent(msg)
		if err != nil || event == nil {
			continue
		}
		if event.Done {
			return
		}
		handle(event)
	}
}

// kiroToolCall 是一次完整的工具调用。
type kiroToolCall struct {
	ID    string
	Name  string
	Input string
}

// kiroOutput 是一次完整响应收集到的内容。
type kiroOutput struct {
	Text      string
	Thinking  string
	Signature string
	Redacted  []string
	Tools     []kiroToolCall
}

// collectKiroOutput 收集非流式响应中的思考、文本与工具调用。
func collectKiroOutput(body io.Reader) kiroOutput {
	var out kiroOutput
	var text strings.Builder
	var thinking strings.Builder
	var tools []kiroToolCall
	var current *kiroToolCall

	flush := func() {
		if current != nil {
			tools = append(tools, *current)
			current = nil
		}
	}

	readKiroEvents(body, func(ev *kiro.KiroEvent) {
		switch ev.Type {
		case "reasoning":
			if ev.Thinking != "" {
				thinking.WriteString(ev.Thinking)
			}
			if ev.Signature != "" {
				out.Signature = ev.Signature
			}
			if ev.Redacted != "" {
				out.Redacted = append(out.Redacted, ev.Redacted)
			}
		case "delta":
			text.WriteString(ev.Content)
		case "toolUse":
			if ev.ToolUseID != "" && current != nil && ev.ToolUseID != current.ID {
				flush()
			}
			if current == nil {
				current = &kiroToolCall{ID: ev.ToolUseID}
			}
			if ev.ToolName != "" {
				current.Name = ev.ToolName
			}
			if ev.ToolInput != "" {
				current.Input += ev.ToolInput
			}
			if ev.ToolStop {
				flush()
			}
		}
	})
	flush()
	out.Text = text.String()
	out.Thinking = thinking.String()
	out.Tools = tools
	return out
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
	thinkingOpen := false
	thinkingSignature := ""
	sawTool := false
	var acc toolAcc

	closeText := func() {
		if !textOpen {
			return
		}
		fmt.Fprint(w, kiro.AnthropicBlockStop(index))
		index++
		textOpen = false
	}

	closeThinking := func() {
		if !thinkingOpen {
			return
		}
		if thinkingSignature != "" {
			fmt.Fprint(w, kiro.AnthropicSignatureDelta(index, thinkingSignature))
		}
		fmt.Fprint(w, kiro.AnthropicBlockStop(index))
		index++
		thinkingOpen = false
		thinkingSignature = ""
	}

	flushTool := func() {
		if !acc.active {
			return
		}
		closeThinking()
		closeText()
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
		case "reasoning":
			if event.Redacted != "" {
				closeThinking()
				closeText()
				fmt.Fprint(w, kiro.AnthropicRedactedStart(index, event.Redacted))
				fmt.Fprint(w, kiro.AnthropicBlockStop(index))
				index++
				flush()
				continue
			}
			if event.Signature != "" {
				thinkingSignature = event.Signature
			}
			if event.Thinking != "" {
				if !thinkingOpen {
					fmt.Fprint(w, kiro.AnthropicThinkingStart(index, ""))
					thinkingOpen = true
				}
				fmt.Fprint(w, kiro.AnthropicThinkingDelta(index, event.Thinking))
				flush()
			}
		case "delta":
			if event.Content == "" {
				continue
			}
			closeThinking()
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
	closeThinking()
	flushTool()
	closeText()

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
	var thinking strings.Builder
	var signature string
	var redacted []string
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
		case "reasoning":
			if event.Thinking != "" {
				thinking.WriteString(event.Thinking)
			}
			if event.Signature != "" {
				signature = event.Signature
			}
			if event.Redacted != "" {
				redacted = append(redacted, event.Redacted)
			}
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

	content := make([]interface{}, 0, len(redacted)+2+len(tools))
	for _, data := range redacted {
		content = append(content, map[string]string{"type": "redacted_thinking", "data": data})
	}
	if thinking.Len() > 0 {
		block := map[string]interface{}{"type": "thinking", "thinking": thinking.String()}
		if signature != "" {
			block["signature"] = signature
		}
		content = append(content, block)
	}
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
		id := kiro.AnthropicModelID(m.ID)
		// 超集：同时满足 OpenAI（object/owned_by/created）与
		// Anthropic（type/display_name/created_at）两套模型列表格式。
		models = append(models, map[string]interface{}{
			"id":                id,
			"object":            "model",
			"created":           1700000000,
			"owned_by":          "kiro",
			"type":              "model",
			"display_name":      id,
			"created_at":        "2024-11-01T00:00:00Z",
			"kiro_id":           m.ID,
			"max_input_tokens":  m.MaxInputTokens,
			"max_output_tokens": m.MaxOutputTokens,
		})
	}

	firstID, lastID := "", ""
	if len(models) > 0 {
		firstID = models[0]["id"].(string)
		lastID = models[len(models)-1]["id"].(string)
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"object":   "list",
		"data":     models,
		"has_more": false,
		"first_id": firstID,
		"last_id":  lastID,
	})
}
