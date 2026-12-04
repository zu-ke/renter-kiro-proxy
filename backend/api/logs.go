package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"renter-kiro-proxy/usage"
)

func parseIntDefault(s string, def int) int {
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return n
}

func splitCSV(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func parseFilter(r *http.Request) usage.Filter {
	q := r.URL.Query()
	f := usage.Filter{
		Q:        strings.TrimSpace(q.Get("q")),
		Model:    strings.TrimSpace(q.Get("model")),
		Account:  strings.TrimSpace(q.Get("account")),
		Protocol: strings.TrimSpace(q.Get("protocol")),
		Status:   strings.TrimSpace(q.Get("status")),
		Errors:   splitCSV(q.Get("errors")),
	}
	switch q.Get("stream") {
	case "true":
		v := true
		f.Stream = &v
	case "false":
		v := false
		f.Stream = &v
	}
	for _, c := range splitCSV(q.Get("codes")) {
		if n, err := strconv.Atoi(c); err == nil {
			f.Codes = append(f.Codes, n)
		}
	}
	if since := q.Get("since"); since != "" {
		if t, err := time.Parse(time.RFC3339, since); err == nil {
			f.Since = &t
		} else if n, err := strconv.ParseInt(since, 10, 64); err == nil {
			t := time.Unix(n, 0)
			f.Since = &t
		}
	}
	return f
}

// handleLogs: GET /api/logs（查询），DELETE /api/logs（清空）。
func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		f := parseFilter(r)
		limit := parseIntDefault(r.URL.Query().Get("limit"), 50)
		offset := parseIntDefault(r.URL.Query().Get("offset"), 0)
		entries, total := s.logs.Query(f, limit, offset)
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"logs":  entries,
			"total": total,
		})
	case http.MethodDelete:
		n := s.logs.Clear()
		writeJSON(w, http.StatusOK, map[string]interface{}{"success": true, "cleared": n})
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleLogsStats: GET /api/logs/stats
func (s *Server) handleLogsStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, http.StatusOK, s.logs.Stats())
}

// handleLogByID: GET /api/logs/{id}
func (s *Server) handleLogByID(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/logs/")
	if id == "" || strings.Contains(id, "/") {
		writeError(w, http.StatusNotFound, "log not found")
		return
	}
	entry, ok := s.logs.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "log not found")
		return
	}
	writeJSON(w, http.StatusOK, entry)
}
