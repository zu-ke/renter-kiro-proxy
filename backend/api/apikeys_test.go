package api

import (
	"path/filepath"
	"testing"
)

func TestKeyStoreCreateValidateDelete(t *testing.T) {
	path := filepath.Join(t.TempDir(), "apikeys.json")
	s := newKeyStore(path)

	entry, err := s.create("Claude Code", "")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if len(entry.Key) < 20 || entry.Key[:3] != "kp_" {
		t.Fatalf("unexpected key: %q", entry.Key)
	}
	if !s.validate(entry.Key) {
		t.Fatal("created key should validate")
	}
	if s.validate("kp_wrong") {
		t.Fatal("unknown key must not validate")
	}

	// 重新加载后密钥仍有效，使用统计也保留在内存模型里
	s2 := newKeyStore(path)
	if err := s2.load(); err != nil {
		t.Fatalf("load: %v", err)
	}
	if !s2.validate(entry.Key) {
		t.Fatal("key should survive reload")
	}

	if !s.delete(entry.ID) {
		t.Fatal("delete should succeed")
	}
	if s.validate(entry.Key) {
		t.Fatal("deleted key must not validate")
	}
}

func TestKeyStoreCustomKeyAndDuplicate(t *testing.T) {
	s := newKeyStore(filepath.Join(t.TempDir(), "apikeys.json"))

	custom := "kp_51b702df65003888d5f155564d25db9c"
	entry, err := s.create("imported", custom)
	if err != nil {
		t.Fatalf("create custom: %v", err)
	}
	if entry.Key != custom {
		t.Fatalf("key = %q", entry.Key)
	}
	if _, err := s.create("duplicate", custom); err == nil {
		t.Fatal("duplicate key should be rejected")
	}
	if _, err := s.create("short", "abc"); err == nil {
		t.Fatal("short key should be rejected")
	}
	if _, err := s.create("space", "kp_aaaa bbbb cccc dddd"); err == nil {
		t.Fatal("key with spaces should be rejected")
	}
}
