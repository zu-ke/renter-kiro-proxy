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

func writeGeminiError(w http.ResponseWriter, status int, message string) {
	name := "INVALID_ARGUMENT"
	switch status {
	case http.StatusUnauthorized:
		name = "UNAUTHENTICATED"
	case http.StatusNotFound:
		name = "NOT_FOUND"
	case http.StatusMethodNotAllowed:
		name = "FAILED_PRECONDITION"
	case http.StatusTooManyRequests:
		name = "RESOURCE_EXHAUSTED"
	case http.StatusInternalServerError:
		name = "INTERNAL"
	case http.StatusServiceUnavailable:
		name = "UNAVAILABLE"
	}
	writeJSON(w, status, map[string]interface{}{
		"error": map[string]interface{}{
			"code":    status,
			"message": message,
			"status":  name,
		},
	})
}

func geminiModelObject(m kiro.CatalogModel) map[string]interface{} {
	id := kiro.AnthropicModelID(m.ID)
	obj := map[string]interface{}{
		"name":                       "models/" + id,
		"displayName":                id,
		"description":                "Kiro upstream model " + m.ID,
		"supportedGenerationMethods": []string{"generateContent", "streamGenerateContent", "countTokens"},
	}
	if m.MaxInputTokens > 0 {
		obj["inputTokenLimit"] = int(m.MaxInputTokens)
	}
	if m.MaxOutputTokens > 0 {
		obj["outputTokenLimit"] = int(m.MaxOutputTokens)
	}
	return obj
}

// handleGemini handles /v1beta/models and /v1beta/models/{model}:action.
func (s *Server) handleGemini(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/v1beta/models")
	rest = strings.TrimPrefix(rest, "/")

	if rest == "" {
		if r.Method != http.MethodGet {
			writeGeminiError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.geminiListModels(w, r)
		return
	}

	modelPart, action := rest, ""
	if i := strings.LastIndex(rest, ":"); i >= 0 {
		modelPart, action = rest[:i], rest[i+1:]
	}
	model := strings.TrimPrefix(modelPart, "models/")

	switch action {
	case "":
		if r.Method != http.MethodGet {
			writeGeminiError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.geminiGetModel(w, r, model)
	case "generateContent":
		s.handleGeminiGenerate(w, r, model, false)
	case "streamGenerateContent":
		s.handleGeminiGenerate(w, r, model, true)
	case "countTokens":
		s.handleGeminiCountTokens(w, r)
	default:
		writeGeminiError(w, http.StatusNotFound, "unknown method "+action)
	}
}

func (s *Server) geminiListModels(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := timeoutContext(r, 8*time.Second)
	s.store.ensureFresh(ctx, s.catalogCreds)
	cancel()

	catalog := s.enabledCatalog()
	models := make([]map[string]interface{}, 0, len(catalog))
	for _, m := range catalog {
		models = append(models, geminiModelObject(m))
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"models": models})
}

func (s *Server) geminiGetModel(w http.ResponseWriter, r *http.Request, model string) {
	ctx, cancel := timeoutContext(r, 8*time.Second)
	s.store.ensureFresh(ctx, s.catalogCreds)
	cancel()

	for _, m := range s.enabledCatalog() {
		if m.ID == model || kiro.AnthropicModelID(m.ID) == model {
			writeJSON(w, http.StatusOK, geminiModelObject(m))
			return
		}
	}
	writeGeminiError(w, http.StatusNotFound, fmt.Sprintf("model %q not found", model))
}

func (s *Server) handleGeminiGenerate(w http.ResponseWriter, r *http.Request, model string, stream bool) {
	if r.Method != http.MethodPost {
		writeGeminiError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	entry := usage.NewEntry("gemini", r.URL.Path, model, stream, s.logs.BodyLimit())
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
		writeGeminiError(w, status, errMsg)
		return
	}
	entry.SetRequest(body)
	entry.SetInputEstimate(body)
	if !utf8.Valid(body) {
		status = http.StatusBadRequest
		errMsg = "request body is not valid UTF-8"
		writeGeminiError(w, status, errMsg)
		return
	}

	var req kiro.GeminiRequest
	if err := json.Unmarshal(body, &req); err != nil {
		status = http.StatusBadRequest
		errMsg = fmt.Sprintf("invalid JSON: %v", err)
		writeGeminiError(w, status, errMsg)
		return
	}

	spec := structured.FromGemini(&req)
	conv, err := kiro.GeminiToAnthropic(&req)
	if err != nil {
		status = http.StatusBadRequest
		errMsg = err.Error()
		writeGeminiError(w, status, errMsg)
		return
	}
	conv.Model = model
	if spec != nil {
		entry.Structured = true
		if err := spec.Apply(conv); err != nil {
			status = http.StatusBadRequest
			errMsg = err.Error()
			entry.StructuredError = errMsg
			writeGeminiError(w, status, errMsg)
			return
		}
	}

	resp, err := s.prepareAndSend(r.Context(), conv, entry)
	if err != nil {
		if se, ok := err.(*statusError); ok {
			status = se.status
			errMsg = se.msg
			writeGeminiError(w, se.status, se.msg)
			return
		}
		status = http.StatusServiceUnavailable
		errMsg = err.Error()
		writeGeminiError(w, status, err.Error())
		return
	}
	defer resp.Body.Close()

	if spec != nil {
		out, serr := collectStructured(resp.Body, spec, entry)
		if serr != nil {
			status = http.StatusUnprocessableEntity
			errMsg = serr.Error()
			entry.StructuredError = errMsg
			writeGeminiError(w, status, errMsg)
			return
		}
		entry.StructuredValid = true
		if stream {
			structuredGeminiStream(w, out, model, entry)
		} else {
			structuredGeminiNonStream(w, out, model, entry)
		}
		return
	}

	if stream {
		geminiStreamResponse(w, resp.Body, model, entry)
		return
	}
	geminiNonStreamResponse(w, resp.Body, model, entry)
}

func parseJSONObject(s string) map[string]interface{} {
	var m map[string]interface{}
	if err := json.Unmarshal([]byte(s), &m); err != nil || m == nil {
		return map[string]interface{}{}
	}
	return m
}

func geminiUsage() map[string]int {
	return map[string]int{"promptTokenCount": 0, "candidatesTokenCount": 0, "totalTokenCount": 0}
}

func geminiUsageWith(prompt, candidates, total int) map[string]int {
	if total == 0 {
		total = prompt + candidates
	}
	return map[string]int{
		"promptTokenCount":     prompt,
		"candidatesTokenCount": candidates,
		"totalTokenCount":      total,
	}
}

func geminiResponse(model string, parts []map[string]interface{}, finish string, u map[string]int) map[string]interface{} {
	if u == nil {
		u = geminiUsage()
	}
	candidate := map[string]interface{}{
		"content": map[string]interface{}{"role": "model", "parts": parts},
		"index":   0,
	}
	if finish != "" {
		candidate["finishReason"] = finish
	}
	return map[string]interface{}{
		"candidates":    []interface{}{candidate},
		"usageMetadata": u,
		"modelVersion":  model,
	}
}

func geminiNonStreamResponse(w http.ResponseWriter, body io.Reader, model string, entry *usage.Entry) {
	out := collectKiroOutput(body, entry)

	parts := make([]map[string]interface{}, 0, 2+len(out.Tools))
	if out.Thinking != "" {
		parts = append(parts, map[string]interface{}{"text": out.Thinking, "thought": true})
	}
	if out.Text != "" {
		parts = append(parts, map[string]interface{}{"text": out.Text})
	}
	for _, t := range out.Tools {
		parts = append(parts, map[string]interface{}{
			"functionCall": map[string]interface{}{
				"name": t.Name,
				"args": parseJSONObject(t.Input),
			},
		})
	}
	prompt := out.InputTokens + out.CacheReadTokens + out.CacheWriteTokens
	writeJSONLogged(w, http.StatusOK,
		geminiResponse(model, parts, "STOP", geminiUsageWith(prompt, out.OutputTokens, out.TotalTokens)), entry)
}

func geminiStreamResponse(w http.ResponseWriter, body io.Reader, model string, entry *usage.Entry) {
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

	var acc toolAcc
	var outBuf strings.Builder
	flushTool := func() {
		if !acc.active {
			return
		}
		send(geminiResponse(model, []map[string]interface{}{{
			"functionCall": map[string]interface{}{
				"name": acc.name,
				"args": parseJSONObject(acc.input.String()),
			},
		}}, "", nil))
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
			send(geminiResponse(model, []map[string]interface{}{{"text": ev.Thinking, "thought": true}}, "", nil))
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
			send(geminiResponse(model, []map[string]interface{}{{"text": ev.Content}}, "", nil))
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
	prompt, completion, total := 0, 0, 0
	if entry != nil {
		prompt = entry.InputTokens + entry.CacheReadTokens + entry.CacheWriteTokens
		completion = entry.OutputTokens
		total = entry.TotalTokens
	}
	send(geminiResponse(model, []map[string]interface{}{}, "STOP", geminiUsageWith(prompt, completion, total)))
}

func (s *Server) handleGeminiCountTokens(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeGeminiError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 32*1024*1024))
	writeJSON(w, http.StatusOK, map[string]interface{}{"totalTokens": len(body)/4 + 1})
}
