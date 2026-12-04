package usage

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestJSONLPersistenceReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.jsonl")
	s := NewStore(100, 4096)
	if err := s.EnablePersistence(path, 1); err != nil {
		t.Fatalf("enable: %v", err)
	}

	e1 := NewEntry("anthropic", "/v1/messages", "m", true, 4096)
	e1.AccountID = "acc-1"
	e1.SetRequest([]byte(`{"model":"m"}`))
	e1.AppendResponse("data: hello\n\n")
	e1.Finish(200, "")
	s.Add(e1)

	e2 := NewEntry("openai", "/v1/chat/completions", "m2", false, 4096)
	e2.Finish(200, "")
	s.Add(e2)

	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	reloaded := NewStore(100, 4096)
	if err := reloaded.EnablePersistence(path, 1); err != nil {
		t.Fatalf("reload: %v", err)
	}
	defer reloaded.Close()

	if _, ok := reloaded.Get(e1.ID); !ok {
		t.Fatalf("entry %s not restored", e1.ID)
	}
	got, ok := reloaded.Get(e2.ID)
	if !ok {
		t.Fatalf("entry %s not restored", e2.ID)
	}
	if got.Stream || got.Protocol != "openai" {
		t.Fatalf("restored entry mismatch: %+v", got)
	}
}

func TestJSONLRotation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.jsonl")
	s := NewStore(100, 4*1024*1024)
	if err := s.EnablePersistence(path, 1); err != nil {
		t.Fatalf("enable: %v", err)
	}

	big := strings.Repeat("x", 700*1024)
	for i := 0; i < 3; i++ {
		e := NewEntry("anthropic", "/v1/messages", "m", true, 4*1024*1024)
		e.ResponseBody = fmt.Sprintf(`{"i":%d,"pad":%q}`, i, big)
		e.Finish(200, "")
		s.Add(e)
	}
	s.Close()

	// 轮转后应保留当前文件和 .1 文件，最多两个。
	reloaded := NewStore(100, 4*1024*1024)
	if err := reloaded.EnablePersistence(path, 1); err != nil {
		t.Fatalf("reload: %v", err)
	}
	defer reloaded.Close()

	entries, total := reloaded.Query(Filter{}, 10, 0)
	if total == 0 || len(entries) == 0 {
		t.Fatalf("expected entries after rotation, got %d", total)
	}
}
