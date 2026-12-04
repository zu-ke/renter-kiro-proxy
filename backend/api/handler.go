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
	"kiro-proxy/usage"
)

// Server holds shared dependencies for all handlers.
type Server struct {
	cfg   *config.Config
	pool  *pool.Pool
	store *modelStore
	keys  *keyStore
	logs  *usage.Store
}

func NewServer(cfg *config.Config, p *pool.Pool) *Server {
	s := &Server{
		cfg:   cfg,
		pool:  p,
		store: newModelStore(cfg.ModelsFile),
		keys:  newKeyStore(cfg.APIKeysFile),
		logs:  usage.NewStore(cfg.LogLimit, cfg.LogBodyLimit),
	}
	if err := s.keys.load(); err != nil {
		log.Printf(`{"level":"warn","msg":"apikeys load failed","err":%q}`, err.Error())
	}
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

	adminAuth := middleware.APIKeyAuth(s.cfg.ProxyAPIKey)
	clientAuth := middleware.ClientAuth(s.cfg.ProxyAPIKey, s.keys.validate)

	// Anthropic-compatible endpoints
	mux.Handle("/v1/messages", clientAuth(http.HandlerFunc(s.handleMessages)))
	mux.Handle("/v1/messages/count_tokens", clientAuth(http.HandlerFunc(s.handleCountTokens)))
	mux.Handle("/v1/models", clientAuth(http.HandlerFunc(s.handleModels)))

	// OpenAI-compatible endpoints
	mux.Handle("/v1/chat/completions", clientAuth(http.HandlerFunc(s.handleChatCompletions)))

	// Gemini-compatible endpoints
	mux.Handle("/v1beta/models", clientAuth(http.HandlerFunc(s.handleGemini)))
	mux.Handle("/v1beta/models/", clientAuth(http.HandlerFunc(s.handleGemini)))

	// Admin endpoints: only PROXY_API_KEY can access these.
	mux.Handle("/api/accounts", adminAuth(http.HandlerFunc(s.handleAccounts)))
	mux.Handle("/api/accounts/", adminAuth(http.HandlerFunc(s.handleAccountByID)))
	mux.Handle("/api/stats", adminAuth(http.HandlerFunc(s.handleStats)))
	mux.Handle("/api/models", adminAuth(http.HandlerFunc(s.handleModelsAdmin)))
	mux.Handle("/api/models/refresh", adminAuth(http.HandlerFunc(s.handleModelsRefresh)))
	mux.Handle("/api/settings", adminAuth(http.HandlerFunc(s.handleSettings)))
	mux.Handle("/api/events", adminAuth(http.HandlerFunc(s.handleEvents)))
	mux.Handle("/api/logs", adminAuth(http.HandlerFunc(s.handleLogs)))
	mux.Handle("/api/logs/stats", adminAuth(http.HandlerFunc(s.handleLogsStats)))
	mux.Handle("/api/logs/", adminAuth(http.HandlerFunc(s.handleLogByID)))
	mux.Handle("/api/keys", adminAuth(http.HandlerFunc(s.handleAPIKeys)))
	mux.Handle("/api/keys/", adminAuth(http.HandlerFunc(s.handleAPIKeyByID)))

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

// writeJSONLogged 写出响应，并把响应体记录到使用日志。
func writeJSONLogged(w http.ResponseWriter, status int, v interface{}, entry *usage.Entry) {
	b, err := json.Marshal(v)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to encode response")
		return
	}
	if entry != nil {
		entry.SetResponse(string(b))
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(b)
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
