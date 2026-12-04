package api

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"

	"renter-kiro-proxy/kiro"
	"renter-kiro-proxy/storage"
)

const catalogTTL = 10 * time.Minute

// modelStore 缓存 Kiro 实时模型目录，并保存下游可用的模型白名单。
type modelStore struct {
	mu         sync.Mutex
	file       string
	kv         storage.KV
	catalog    []kiro.CatalogModel
	fetchedAt  time.Time
	restricted bool
	enabled    map[string]bool // Kiro SKU -> enabled（restricted 时生效）
	lastErr    string
}

type modelPrefs struct {
	Restricted bool     `json:"restricted"`
	Enabled    []string `json:"enabled"`
}

func newModelStore(file string) *modelStore {
	s := &modelStore{file: file, enabled: map[string]bool{}}
	if file != "" {
		if data, err := os.ReadFile(file); err == nil {
			var st modelPrefs
			if json.Unmarshal(data, &st) == nil {
				s.applyPrefs(st)
			}
		}
	}
	return s
}

func newModelStoreKV(kv storage.KV) *modelStore {
	s := &modelStore{kv: kv, enabled: map[string]bool{}}
	if kv != nil {
		var st modelPrefs
		if ok, err := kv.Load("models", &st); err == nil && ok {
			s.applyPrefs(st)
		}
	}
	return s
}

func (s *modelStore) applyPrefs(st modelPrefs) {
	s.restricted = st.Restricted
	for _, id := range st.Enabled {
		s.enabled[id] = true
	}
}

func (s *modelStore) saveLocked() {
	ids := make([]string, 0, len(s.enabled))
	for id := range s.enabled {
		ids = append(ids, id)
	}
	st := modelPrefs{Restricted: s.restricted, Enabled: ids}
	if s.kv != nil {
		_ = s.kv.Save("models", st)
		return
	}
	if s.file == "" {
		return
	}
	data, _ := json.MarshalIndent(st, "", "  ")
	_ = os.WriteFile(s.file, data, 0600)
}

// isAllowed 判断下游是否可以调用某模型（未设置白名单时全部放行）。
func (s *modelStore) isAllowed(kiroID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.restricted {
		return true
	}
	return s.enabled[kiroID]
}

// refresh 强制从 Kiro 控制面拉取一次模型目录。
func (s *modelStore) refresh(ctx context.Context, creds func(ctx context.Context) (token, region, profileArn string, err error)) error {
	token, region, arn, err := creds(ctx)
	if err != nil {
		s.setErr(err)
		return err
	}
	models, err := kiro.ListModels(ctx, token, region, arn)
	if err != nil {
		s.setErr(err)
		return err
	}
	if len(models) == 0 {
		err := fmt.Errorf("模型目录为空")
		s.setErr(err)
		return err
	}
	s.mu.Lock()
	s.catalog = models
	s.fetchedAt = time.Now()
	s.lastErr = ""
	s.mu.Unlock()
	return nil
}

func (s *modelStore) setErr(err error) {
	s.mu.Lock()
	s.lastErr = err.Error()
	s.mu.Unlock()
}

// ensureFresh 在缓存过期时刷新（失败时保留旧缓存）。
func (s *modelStore) ensureFresh(ctx context.Context, creds func(ctx context.Context) (token, region, profileArn string, err error)) {
	s.mu.Lock()
	fresh := len(s.catalog) > 0 && time.Since(s.fetchedAt) < catalogTTL
	s.mu.Unlock()
	if !fresh {
		_ = s.refresh(ctx, creds)
	}
}

// view 返回目录与白名单快照。
func (s *modelStore) view() (catalog []kiro.CatalogModel, fetched time.Time, restricted bool, enabled map[string]bool, lastErr string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	catalog = append([]kiro.CatalogModel(nil), s.catalog...)
	fetched = s.fetchedAt
	restricted = s.restricted
	enabled = make(map[string]bool, len(s.enabled))
	for k, v := range s.enabled {
		enabled[k] = v
	}
	lastErr = s.lastErr
	return
}

// setEnabled 保存白名单（restricted=true 表示只放行列表中的模型）。
func (s *modelStore) setEnabled(ids []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.restricted = true
	s.enabled = make(map[string]bool, len(ids))
	for _, id := range ids {
		s.enabled[id] = true
	}
	s.saveLocked()
}

// allowAll 清除限制。
func (s *modelStore) allowAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.restricted = false
	s.enabled = map[string]bool{}
	s.saveLocked()
}
