package storage

import (
	"encoding/json"
	"os"
	"sync"
)

// KV 是持久化键值存储的抽象。文件后端与 PostgreSQL 后端都实现它。
// key 是逻辑名（accounts/settings/apikeys/models/events/stats），
// 文件后端把它映射到具体路径，PostgreSQL 后端写入 kiro_kv 表。
type KV interface {
	Load(key string, dest interface{}) (bool, error)
	Save(key string, value interface{}) error
	Close() error
}

// FileKV 把每个 key 映射到单独的 JSON 文件，写入使用临时文件 + fsync + rename。
type FileKV struct {
	mu    sync.Mutex
	paths map[string]string
}

func NewFileKV(paths map[string]string) *FileKV {
	cp := make(map[string]string, len(paths))
	for k, v := range paths {
		cp[k] = v
	}
	return &FileKV{paths: cp}
}

func (f *FileKV) Load(key string, dest interface{}) (bool, error) {
	path := f.paths[key]
	if path == "" {
		return false, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if err := json.Unmarshal(data, dest); err != nil {
		return false, err
	}
	return true, nil
}

func (f *FileKV) Save(key string, value interface{}) error {
	path := f.paths[key]
	if path == "" {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return WriteJSON(path, value)
}

func (f *FileKV) Close() error { return nil }
