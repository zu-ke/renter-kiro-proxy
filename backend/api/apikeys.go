package api

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"renter-kiro-proxy/storage"
)

// APIKey 是面板创建的下游调用密钥。
// PROXY_API_KEY 只用于登录管理面板；下游客户端使用这里创建的密钥。
type APIKey struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Key        string     `json:"key"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	Requests   int64      `json:"requests"`
}

type keyStore struct {
	mu   sync.RWMutex
	keys []*APIKey
	idx  map[string]*APIKey
	path string
	kv   storage.KV
}

func newKeyStore(path string) *keyStore {
	return &keyStore{idx: map[string]*APIKey{}, path: path}
}

func newKeyStoreKV(kv storage.KV) *keyStore {
	return &keyStore{idx: map[string]*APIKey{}, kv: kv}
}

func (s *keyStore) load() error {
	var keys []*APIKey
	if s.kv != nil {
		ok, err := s.kv.Load("apikeys", &keys)
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
	} else {
		if s.path == "" {
			return nil
		}
		data, err := os.ReadFile(s.path)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if err := json.Unmarshal(data, &keys); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys = keys
	s.idx = make(map[string]*APIKey, len(keys))
	for _, k := range keys {
		s.idx[k.Key] = k
	}
	return nil
}

// persistLocked 写入持久化后端，调用方需持有锁。
func (s *keyStore) persistLocked() error {
	if s.kv != nil {
		return s.kv.Save("apikeys", s.keys)
	}
	if s.path == "" {
		return nil
	}
	data, err := json.MarshalIndent(s.keys, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return err
	}
	return os.WriteFile(s.path, data, 0600)
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func (s *keyStore) list() []APIKey {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]APIKey, 0, len(s.keys))
	for _, k := range s.keys {
		out = append(out, *k)
	}
	return out
}

// create 创建密钥；custom 非空时使用调用方指定的值（用于迁移已有密钥）。
func (s *keyStore) create(name, custom string) (*APIKey, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "未命名密钥"
	}
	if len(name) > 64 {
		name = name[:64]
	}

	key := strings.TrimSpace(custom)
	if key == "" {
		key = "kp_" + randomHex(16)
	} else {
		if len(key) < 16 || len(key) > 128 {
			return nil, fmt.Errorf("自定义密钥长度需在 16–128 个字符之间")
		}
		if strings.ContainsAny(key, " \t\r\n") {
			return nil, fmt.Errorf("自定义密钥不能包含空白字符")
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.idx[key]; exists {
		return nil, fmt.Errorf("该密钥已存在")
	}

	entry := &APIKey{
		ID:        randomHex(8),
		Name:      name,
		Key:       key,
		CreatedAt: time.Now().UTC(),
	}
	s.keys = append(s.keys, entry)
	s.idx[key] = entry
	if err := s.persistLocked(); err != nil {
		// 回滚内存状态，避免返回一个没有持久化的密钥
		s.keys = s.keys[:len(s.keys)-1]
		delete(s.idx, key)
		return nil, fmt.Errorf("保存失败：%w", err)
	}
	return entry, nil
}

func (s *keyStore) delete(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, k := range s.keys {
		if k.ID == id {
			delete(s.idx, k.Key)
			s.keys = append(s.keys[:i], s.keys[i+1:]...)
			return s.persistLocked() == nil
		}
	}
	return false
}

// validate 校验下游密钥并记录使用情况。
func (s *keyStore) validate(key string) bool {
	if key == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.idx[key]
	if !ok {
		return false
	}
	now := time.Now().UTC()
	entry.LastUsedAt = &now
	entry.Requests++
	return true
}

// handleAPIKeys: GET /api/keys 列表，POST /api/keys 创建。
func (s *Server) handleAPIKeys(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]interface{}{"keys": s.keys.list()})
	case http.MethodPost:
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			writeError(w, http.StatusBadRequest, "failed to read body")
			return
		}
		var req struct {
			Name string `json:"name"`
			Key  string `json:"key"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		entry, err := s.keys.create(req.Name, req.Key)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{"success": true, "key": entry})
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleAPIKeyByID: DELETE /api/keys/{id}
func (s *Server) handleAPIKeyByID(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/keys/")
	if id == "" || strings.Contains(id, "/") {
		writeError(w, http.StatusNotFound, "key not found")
		return
	}
	if !s.keys.delete(id) {
		writeError(w, http.StatusNotFound, "key not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"success": true})
}
