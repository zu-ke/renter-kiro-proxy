package storage

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

func TestFileKVRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	kv := NewFileKV(map[string]string{"demo": path})

	type state struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}
	want := state{Name: "kiro", Count: 7}
	if err := kv.Save("demo", want); err != nil {
		t.Fatalf("save: %v", err)
	}

	var got state
	ok, err := kv.Load("demo", &got)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !ok || got != want {
		t.Fatalf("got %+v ok=%v, want %+v", got, ok, want)
	}

	// 文件必须是合法 JSON，且权限为 0600。
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		t.Fatalf("read file: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("perm = %o, want 600", info.Mode().Perm())
	}

	// 不存在的 key / 文件返回 false 而不是错误。
	var missing state
	ok, err = NewFileKV(map[string]string{"missing": filepath.Join(dir, "nope.json")}).Load("missing", &missing)
	if ok || err != nil {
		t.Fatalf("missing: ok=%v err=%v", ok, err)
	}
}

func TestFileKVConcurrentSaves(t *testing.T) {
	dir := t.TempDir()
	kv := NewFileKV(map[string]string{"a": filepath.Join(dir, "a.json"), "b": filepath.Join(dir, "b.json")})
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			if err := kv.Save("a", map[string]int{"n": n}); err != nil {
				t.Errorf("save a: %v", err)
			}
			if err := kv.Save("b", map[string]int{"n": n}); err != nil {
				t.Errorf("save b: %v", err)
			}
		}(i)
	}
	wg.Wait()

	var got map[string]int
	if ok, err := kv.Load("a", &got); err != nil || !ok || got["n"] < 0 {
		t.Fatalf("load a: %v ok=%v got=%v", err, ok, got)
	}
}
