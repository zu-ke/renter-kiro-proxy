package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"

	"renter-kiro-proxy/kiro"
)

// catalogCreds 提供一个可用的账号凭据用于拉取模型目录。
func (s *Server) catalogCreds(_ context.Context) (string, string, string, error) {
	return s.pool.AccountCreds()
}

// handleModelsAdmin 管理模型目录与下游白名单。
//
// GET  /api/models  -> 目录 + 白名单状态
// PUT  /api/models  -> {enabled:[...]} 或 {allow_all:true}
func (s *Server) handleModelsAdmin(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.store.ensureFresh(r.Context(), s.catalogCreds)
		catalog, fetched, restricted, enabled, lastErr := s.store.view()
		models := make([]map[string]interface{}, 0, len(catalog))
		for _, m := range catalog {
			models = append(models, map[string]interface{}{
				"id":                m.ID,
				"client_id":         kiro.AnthropicModelID(m.ID),
				"max_input_tokens":  m.MaxInputTokens,
				"max_output_tokens": m.MaxOutputTokens,
				"rate_multiplier":   m.RateMultiplier,
				"rate_unit":         m.RateUnit,
				"input_types":       m.InputTypes,
				"enabled":           !restricted || enabled[m.ID],
			})
		}
		resp := map[string]interface{}{
			"models":     models,
			"restricted": restricted,
			"last_error": lastErr,
		}
		if !fetched.IsZero() {
			resp["fetched_at"] = fetched.UTC().Format("2006-01-02T15:04:05Z")
		}
		writeJSON(w, http.StatusOK, resp)
	case http.MethodPut:
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			writeError(w, http.StatusBadRequest, "failed to read body")
			return
		}
		var req struct {
			Enabled  []string `json:"enabled"`
			AllowAll bool     `json:"allow_all"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		if req.AllowAll {
			s.store.allowAll()
		} else {
			s.store.setEnabled(req.Enabled)
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{"success": true})
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleModelsRefresh 强制从 Kiro 重新拉取模型目录。
func (s *Server) handleModelsRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if err := s.store.refresh(r.Context(), s.catalogCreds); err != nil {
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"success": false,
			"error":   err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"success": true})
}
