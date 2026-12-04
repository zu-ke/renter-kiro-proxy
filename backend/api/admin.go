package api

import (
	"encoding/json"
	"io"
	"net/http"

	"renter-kiro-proxy/pool"
)

// handleAccounts dispatches GET and POST on /api/accounts
func (s *Server) handleAccounts(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		accounts := s.pool.ListAccounts()
		if accounts == nil {
			accounts = []map[string]interface{}{}
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{"accounts": accounts})
	case http.MethodPost:
		body, err := io.ReadAll(io.LimitReader(r.Body, 10*1024*1024))
		if err != nil {
			writeError(w, http.StatusBadRequest, "failed to read body")
			return
		}
		// Accept either a single account or an array
		var raws []pool.RawAccount
		if err := json.Unmarshal(body, &raws); err != nil {
			// Try single object
			var single pool.RawAccount
			if err2 := json.Unmarshal(body, &single); err2 != nil {
				writeError(w, http.StatusBadRequest, "invalid JSON: expected account object or array")
				return
			}
			raws = []pool.RawAccount{single}
		}
		if len(raws) == 0 {
			writeError(w, http.StatusBadRequest, "no accounts provided")
			return
		}
		var added, skipped int
		var errs []string
		for _, raw := range raws {
			if _, err := s.pool.AddAccount(raw); err != nil {
				skipped++
				errs = append(errs, err.Error())
			} else {
				added++
			}
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"added":   added,
			"skipped": skipped,
			"errors":  errs,
		})
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleDeleteAccount removes an account by ID
func (s *Server) handleDeleteAccount(w http.ResponseWriter, r *http.Request, id string) {
	if !s.pool.RemoveAccount(id) {
		writeError(w, http.StatusNotFound, "account not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// handleTestAccount tests a single account
func (s *Server) handleTestAccount(w http.ResponseWriter, r *http.Request, id string) {
	if err := s.pool.TestAccount(r.Context(), id); err != nil {
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"success": false,
			"error":   err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"success": true})
}

// handleRefreshAccount manually refreshes a single account's token
func (s *Server) handleRefreshAccount(w http.ResponseWriter, r *http.Request, id string) {
	if err := s.pool.RefreshAccount(id); err != nil {
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"success": false,
			"error":   err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"success": true})
}

// handleSetEnabled enables or disables an account manually.
func (s *Server) handleSetEnabled(w http.ResponseWriter, r *http.Request, id string, enabled bool) {
	if err := s.pool.SetAccountEnabled(id, enabled); err != nil {
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"success": false,
			"error":   err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"success": true})
}

// handleStats returns real-time pool statistics
func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, s.pool.Stats())
}
