package api

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"kiro-proxy/config"
	"kiro-proxy/middleware"
	"kiro-proxy/pool"
)

// Server holds shared dependencies for all handlers.
type Server struct {
	cfg   *config.Config
	pool  *pool.Pool
	store *modelStore
}

func NewServer(cfg *config.Config, p *pool.Pool) *Server {
	s := &Server{cfg: cfg, pool: p, store: newModelStore(cfg.ModelsFile)}
	// 启动时后台预热模型目录，避免 /v1/models 首次返回兜底列表
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = s.store.refresh(ctx, s.catalogCreds)
	}()
	return s
}

// NewRouter builds and returns the HTTP mux.
func (s *Server) NewRouter() http.Handler {
	mux := http.NewServeMux()

	auth := middleware.APIKeyAuth(s.cfg.ProxyAPIKey)

	// Anthropic-compatible endpoints
	mux.Handle("/v1/messages", auth(http.HandlerFunc(s.handleMessages)))
	mux.Handle("/v1/messages/count_tokens", auth(http.HandlerFunc(s.handleCountTokens)))
	mux.Handle("/v1/models", auth(http.HandlerFunc(s.handleModels)))

	// OpenAI-compatible endpoints
	mux.Handle("/v1/chat/completions", auth(http.HandlerFunc(s.handleChatCompletions)))

	// Gemini-compatible endpoints
	mux.Handle("/v1beta/models", auth(http.HandlerFunc(s.handleGemini)))
	mux.Handle("/v1beta/models/", auth(http.HandlerFunc(s.handleGemini)))

	// Admin endpoints (API key required)
	mux.Handle("/api/accounts", auth(http.HandlerFunc(s.handleAccounts)))
	mux.Handle("/api/accounts/", auth(http.HandlerFunc(s.handleAccountByID)))
	mux.Handle("/api/stats", auth(http.HandlerFunc(s.handleStats)))
	mux.Handle("/api/models", auth(http.HandlerFunc(s.handleModelsAdmin)))
	mux.Handle("/api/models/refresh", auth(http.HandlerFunc(s.handleModelsRefresh)))
	mux.Handle("/api/settings", auth(http.HandlerFunc(s.handleSettings)))
	mux.Handle("/api/events", auth(http.HandlerFunc(s.handleEvents)))

	// Health check (unauthenticated)
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	})

	// Serve frontend static files
	staticDir := s.cfg.StaticDir
	if staticDir == "" {
		staticDir = "./static"
	}
	fs := http.FileServer(http.Dir(staticDir))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		path := staticDir + r.URL.Path
		if _, err := os.Stat(path); os.IsNotExist(err) {
			http.ServeFile(w, r, staticDir+"/index.html")
			return
		}
		fs.ServeHTTP(w, r)
	})

	return loggingMiddleware(mux)
}

func loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rw := &responseWriter{ResponseWriter: w, status: 200}
		next.ServeHTTP(rw, r)
		log.Printf(`{"level":"info","method":%q,"path":%q,"status":%d}`,
			r.Method, r.URL.Path, rw.status)
	})
}

type responseWriter struct {
	http.ResponseWriter
	status int
}

func (rw *responseWriter) WriteHeader(code int) {
	rw.status = code
	rw.ResponseWriter.WriteHeader(code)
}

// handleAccountByID dispatches sub-paths under /api/accounts/:id/...
func (s *Server) handleAccountByID(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/accounts/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		http.NotFound(w, r)
		return
	}
	id := parts[0]
	action := ""
	if len(parts) > 1 {
		action = parts[1]
	}

	switch {
	case r.Method == http.MethodDelete && action == "":
		s.handleDeleteAccount(w, r, id)
	case r.Method == http.MethodPost && action == "test":
		s.handleTestAccount(w, r, id)
	case (r.Method == http.MethodGet || r.Method == http.MethodPost) && action == "refresh":
		s.handleRefreshAccount(w, r, id)
	case r.Method == http.MethodPost && action == "enable":
		s.handleSetEnabled(w, r, id, true)
	case r.Method == http.MethodPost && action == "disable":
		s.handleSetEnabled(w, r, id, false)
	case r.Method == http.MethodPost && action == "quota":
		s.handleQuota(w, r, id)
	case r.Method == http.MethodPost && action == "diagnose":
		s.handleDiagnose(w, r, id)
	case (r.Method == http.MethodPut || r.Method == http.MethodPost) && action == "proxy":
		s.handleProxy(w, r, id)
	default:
		http.NotFound(w, r)
	}
}

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// writeAnthropicError 返回与官方一致的错误信封：
// {"type":"error","error":{"type":"...","message":"..."}}
func writeAnthropicError(w http.ResponseWriter, status int, msg string) {
	etype := "api_error"
	switch {
	case status == http.StatusBadRequest:
		etype = "invalid_request_error"
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		etype = "authentication_error"
	case status == http.StatusNotFound:
		etype = "not_found_error"
	case status == http.StatusTooManyRequests:
		etype = "rate_limit_error"
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"type":  "error",
		"error": map[string]string{"type": etype, "message": msg},
	})
}
