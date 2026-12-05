package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"renter-kiro-proxy/cache"
	"renter-kiro-proxy/kiro"
	"renter-kiro-proxy/structured"
	"renter-kiro-proxy/usage"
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

	entry := usage.NewEntry("anthropic", "/v1/messages", "", false, s.logs.BodyLimit())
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
		writeAnthropicError(w, status, errMsg)
		return
	}
	entry.SetRequest(body)
	entry.SetInputEstimate(body)
	if !utf8.Valid(body) {
		status = http.StatusBadRequest
		errMsg = "request body is not valid UTF-8; make sure your client sends UTF-8 encoded JSON"
		writeAnthropicError(w, status, errMsg)
		return
	}

	var req kiro.AnthropicRequest
	if err := json.Unmarshal(body, &req); err != nil {
		status = http.StatusBadRequest
		errMsg = fmt.Sprintf("invalid JSON: %v", err)
		writeAnthropicError(w, status, errMsg)
		return
	}
	entry.Model = req.Model
	entry.Stream = req.Stream

	spec := structured.FromAnthropic(&req)
	if spec != nil {
		entry.Structured = true
		if err := spec.Apply(&req); err != nil {
			status = http.StatusBadRequest
			errMsg = err.Error()
			entry.StructuredError = errMsg
			writeAnthropicError(w, status, errMsg)
			return
		}
	}

	resp, err := s.prepareAndSend(r.Context(), &req, entry)
	if err != nil {
		if se, ok := err.(*statusError); ok {
			status = se.status
			errMsg = se.msg
			writeAnthropicError(w, se.status, se.msg)
			return
		}
		status = http.StatusServiceUnavailable
		errMsg = err.Error()
		writeAnthropicError(w, status, err.Error())
		return
	}
	defer resp.Body.Close()
	cache.Apply(&req, entry.AccountID, req.Model, entry)

	if spec != nil {
		out, serr := collectStructured(resp.Body, spec, entry)
		if serr != nil {
			status = http.StatusUnprocessableEntity
			errMsg = serr.Error()
			entry.StructuredError = errMsg
			writeAnthropicError(w, status, errMsg)
			return
		}
		entry.StructuredValid = true
		if req.Stream {
			structuredAnthropicStream(w, out, req.Model, entry)
		} else {
			structuredAnthropicNonStream(w, out, req.Model, entry)
		}
		return
	}

	if req.Stream {
		streamResponse(w, resp.Body, req.Model, entry)
	} else {
		nonStreamResponse(w, resp.Body, req.Model, entry)
	}
}

// statusError 表示可以直接映射为 HTTP 状态码的请求错误。
type statusError struct {
	status int
	msg    string
}

func (e *statusError) Error() string { return e.msg }

// prepareAndSend 校验模型白名单、构造 Kiro payload 并发送请求。
func (s *Server) prepareAndSend(ctx context.Context, req *kiro.AnthropicRequest, entry *usage.Entry) (*http.Response, error) {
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

	trace := &usage.Trace{}
	resp, err := s.pool.SendRequestTraced(ctx, payload, trace)
	if entry != nil {
		entry.SetAttempts(trace.Attempts)
	}
	if err != nil {
		var ue *kiro.UpstreamError
		if errors.As(err, &ue) && (ue.Status == http.StatusBadRequest || ue.Status == http.StatusNotFound || ue.Status == http.StatusUnprocessableEntity) {
			return nil, &statusError{ue.Status, fmt.Sprintf("upstream error: %v", err)}
		}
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

	InputTokens      int
	OutputTokens     int
	TotalTokens      int
	CacheReadTokens  int
	CacheWriteTokens int
}

// collectKiroOutput 收集非流式响应中的思考、文本、工具调用与 token 统计。
func collectKiroOutput(body io.Reader, entry *usage.Entry) kiroOutput {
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
				if entry != nil {
					entry.MarkFirstToken()
				}
				thinking.WriteString(ev.Thinking)
			}
			if ev.Signature != "" {
				out.Signature = ev.Signature
			}
			if ev.Redacted != "" {
				out.Redacted = append(out.Redacted, ev.Redacted)
			}
		case "usage":
			if ev.InputTokens > 0 {
				out.InputTokens = ev.InputTokens
			}
			if ev.OutputTokens > 0 {
				out.OutputTokens = ev.OutputTokens
			}
			if ev.TotalTokens > 0 {
				out.TotalTokens = ev.TotalTokens
			}
			if ev.CacheReadTokens > 0 {
				out.CacheReadTokens = ev.CacheReadTokens
			}
			if ev.CacheWriteTokens > 0 {
				out.CacheWriteTokens = ev.CacheWriteTokens
			}
			if entry != nil {
				entry.SetUsage(ev.InputTokens, ev.OutputTokens, ev.CacheReadTokens, ev.CacheWriteTokens, ev.TotalTokens)
				entry.SetCacheUsage(ev.CacheReadTokens, ev.CacheWriteTokens, ev.CacheReported)
				entry.SetCredits(ev.Credits)
			}
		case "delta":
			if ev.Content != "" && entry != nil {
				entry.MarkFirstToken()
			}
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
	if entry != nil {
		entry.MarkBodyEnd()
	}
	out.Text = text.String()
	out.Thinking = thinking.String()
	out.Tools = tools
	if entry != nil {
		var est strings.Builder
		est.WriteString(out.Text)
		est.WriteString(out.Thinking)
		for _, t := range out.Tools {
			est.WriteString(t.Input)
		}
		entry.SetOutputEstimate(est.String())
		if out.InputTokens == 0 {
			out.InputTokens = entry.InputTokens
		}
		if out.OutputTokens == 0 {
			out.OutputTokens = entry.OutputTokens
		}
	}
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
func streamResponse(w http.ResponseWriter, body io.Reader, model string, entry *usage.Entry) {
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

	emit(kiro.AnthropicSSEStartWithUsage(model, anthropicUsage(entry, false)))
	flush()

	index := 0
	textOpen := false
	thinkingOpen := false
	thinkingSignature := ""
	sawTool := false
	var outBuf strings.Builder
	var acc toolAcc

	closeText := func() {
		if !textOpen {
			return
		}
		emit(kiro.AnthropicBlockStop(index))
		index++
		textOpen = false
	}

	closeThinking := func() {
		if !thinkingOpen {
			return
		}
		if thinkingSignature != "" {
			emit(kiro.AnthropicSignatureDelta(index, thinkingSignature))
		}
		emit(kiro.AnthropicBlockStop(index))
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
		emit(kiro.AnthropicToolStart(index, id, acc.name))
		input := acc.input.String()
		if strings.TrimSpace(input) == "" {
			input = "{}"
		}
		emit(kiro.AnthropicInputDelta(index, input))
		emit(kiro.AnthropicBlockStop(index))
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
				emit(kiro.AnthropicRedactedStart(index, event.Redacted))
				emit(kiro.AnthropicBlockStop(index))
				index++
				flush()
				continue
			}
			if event.Signature != "" {
				thinkingSignature = event.Signature
			}
			if event.Thinking != "" {
				if entry != nil {
					entry.MarkFirstToken()
				}
				if !thinkingOpen {
					emit(kiro.AnthropicThinkingStart(index, ""))
					thinkingOpen = true
				}
				emit(kiro.AnthropicThinkingDelta(index, event.Thinking))
				outBuf.WriteString(event.Thinking)
				flush()
			}
		case "usage":
			if entry != nil {
				entry.SetUsage(event.InputTokens, event.OutputTokens, event.CacheReadTokens, event.CacheWriteTokens, event.TotalTokens)
				entry.SetCacheUsage(event.CacheReadTokens, event.CacheWriteTokens, event.CacheReported)
				entry.SetCredits(event.Credits)
			}
		case "delta":
			if event.Content == "" {
				continue
			}
			if entry != nil {
				entry.MarkFirstToken()
			}
			closeThinking()
			if !textOpen {
				emit(kiro.AnthropicTextStart(index))
				textOpen = true
			}
			emit(kiro.AnthropicTextDelta(index, event.Content))
			outBuf.WriteString(event.Content)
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
				outBuf.WriteString(event.ToolInput)
			}
			if event.ToolStop {
				flushTool()
			}
		}
	}
	closeThinking()
	flushTool()
	closeText()

	if entry != nil {
		entry.MarkBodyEnd()
		entry.SetOutputEstimate(outBuf.String())
	}
	stop := "end_turn"
	if sawTool {
		stop = "tool_use"
	}
	outputTokens := 0
	if entry != nil {
		outputTokens = entry.OutputTokens
	}
	emit(kiro.AnthropicSSEStopWithUsage(stop, outputTokens, anthropicUsage(entry, true)))
	flush()
}

// nonStreamResponse collects all tokens and returns a full Anthropic response.
func nonStreamResponse(w http.ResponseWriter, body io.Reader, model string, entry *usage.Entry) {
	var sb strings.Builder
	var thinking strings.Builder
	var outBuf strings.Builder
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
				if entry != nil {
					entry.MarkFirstToken()
				}
				thinking.WriteString(event.Thinking)
				outBuf.WriteString(event.Thinking)
			}
			if event.Signature != "" {
				signature = event.Signature
			}
			if event.Redacted != "" {
				redacted = append(redacted, event.Redacted)
			}
		case "usage":
			if entry != nil {
				entry.SetUsage(event.InputTokens, event.OutputTokens, event.CacheReadTokens, event.CacheWriteTokens, event.TotalTokens)
				entry.SetCacheUsage(event.CacheReadTokens, event.CacheWriteTokens, event.CacheReported)
				entry.SetCredits(event.Credits)
			}
		case "delta":
			if event.Content != "" && entry != nil {
				entry.MarkFirstToken()
			}
			sb.WriteString(event.Content)
			outBuf.WriteString(event.Content)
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
				outBuf.WriteString(event.ToolInput)
			}
			if event.ToolStop {
				flushTool()
			}
		}
	}
	flushTool()

	if entry != nil {
		entry.MarkBodyEnd()
		entry.SetOutputEstimate(outBuf.String())
	}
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

	usageMap := anthropicUsage(entry, true)

	resp := map[string]interface{}{
		"id":            kiro.NewAnthropicMessageID(),
		"type":          "message",
		"role":          "assistant",
		"model":         model,
		"stop_reason":   stopReason,
		"stop_sequence": nil,
		"usage":         usageMap,
		"content":       content,
	}
	writeJSONLogged(w, http.StatusOK, resp, entry)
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
