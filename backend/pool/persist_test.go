package pool

import (
	"path/filepath"
	"testing"
	"time"

	"renter-kiro-proxy/storage"
)

func testKV(t *testing.T) storage.KV {
	t.Helper()
	dir := t.TempDir()
	return storage.NewFileKV(map[string]string{
		"accounts": filepath.Join(dir, "accounts.json"),
		"settings": filepath.Join(dir, "settings.json"),
		"events":   filepath.Join(dir, "events.json"),
		"stats":    filepath.Join(dir, "stats.json"),
	})
}

func TestAccountsAndRuntimeStateSurviveRestart(t *testing.T) {
	kv := testKV(t)
	p := NewPool("1.0.0")
	p.SetKV(kv)

	_, err := p.AddAccount(RawAccount{
		ID:           "acc-1",
		Email:        "user@example.com",
		AccessToken:  "access",
		RefreshToken: "refresh",
		ExpiresAt:    "2099/01/01 00:00:00",
		Region:       "us-east-1",
	})
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if err := p.SetAccountEnabled("acc-1", false); err != nil {
		t.Fatalf("disable: %v", err)
	}
	p.UpdateSettings(Settings{MaxRetries: 5, CooldownMinutes: 9, DisableAfterFails: 4})
	p.addEvent("warn", "account", "user@example.com", "测试事件")
	p.persistEvents()
	// 模拟运行期计数器。
	p.mu.RLock()
	acct := p.accounts[0]
	p.mu.RUnlock()
	acct.RecordSuccess(123)
	acct.RecordRetry()
	p.persist()

	p2 := NewPool("1.0.0")
	p2.SetKV(kv)
	if err := p2.LoadState(); err != nil {
		t.Fatalf("load: %v", err)
	}

	list := p2.ListAccounts()
	if len(list) != 1 {
		t.Fatalf("accounts = %d, want 1", len(list))
	}
	got := list[0]
	if got["status"] != "disabled" {
		t.Fatalf("status = %v, want disabled", got["status"])
	}
	if got["total_requests"] != int64(1) {
		t.Fatalf("total_requests = %v, want 1", got["total_requests"])
	}
	if got["retries"] != int64(1) {
		t.Fatalf("retries = %v, want 1", got["retries"])
	}

	st := p2.GetSettings()
	if st.MaxRetries != 5 || st.CooldownMinutes != 9 || st.DisableAfterFails != 4 {
		t.Fatalf("settings = %+v", st)
	}
	found := false
	for _, ev := range p2.Events(10) {
		if ev.Message == "测试事件" {
			found = true
		}
	}
	if !found {
		t.Fatalf("event not restored: %+v", p2.Events(10))
	}
}

func TestStatsSurviveRestart(t *testing.T) {
	kv := testKV(t)
	p := NewPool("1.0.0")
	p.SetKV(kv)
	p.persistStats()
	p2 := NewPool("1.0.0")
	p2.SetKV(kv)
	if err := p2.LoadState(); err != nil {
		t.Fatalf("load: %v", err)
	}
	st := p2.Stats()
	if _, ok := st["totalRequests"]; !ok {
		t.Fatalf("missing totalRequests: %+v", st)
	}
}

func TestCooldownExpiresOnRestart(t *testing.T) {
	kv := testKV(t)
	p := NewPool("1.0.0")
	p.SetKV(kv)
	if _, err := p.AddAccount(RawAccount{
		ID:        "acc-2",
		Email:     "e@example.com",
		ExpiresAt: "2099/01/01 00:00:00",
	}); err != nil {
		t.Fatalf("add: %v", err)
	}
	p.mu.RLock()
	acct := p.accounts[0]
	p.mu.RUnlock()
	acct.RecordFailure("boom", time.Minute, 0)
	acct.RecordFailure("boom", time.Minute, 0)
	acct.RecordFailure("boom", time.Minute, 0)
	if acct.StatusString() != "cooling" {
		t.Fatalf("status = %s, want cooling", acct.StatusString())
	}
	p.persist()

	p2 := NewPool("1.0.0")
	p2.SetKV(kv)
	if err := p2.LoadState(); err != nil {
		t.Fatalf("load: %v", err)
	}
	list := p2.ListAccounts()
	if list[0]["status"] != "cooling" {
		t.Fatalf("restored status = %v, want cooling", list[0]["status"])
	}
}
