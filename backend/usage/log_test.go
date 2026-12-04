package usage

import (
	"testing"
	"time"
)

func TestStoreQueryFilters(t *testing.T) {
	s := NewStore(10, 1024)

	e1 := NewEntry("anthropic", "/v1/messages", "claude-opus-5-5", true, 1024)
	e1.SetAttempts([]Attempt{{AccountID: "a1", Email: "a@example.com", Status: 200}})
	e1.SetUsage(10, 20, 5, 0, 35)
	e1.Finish(200, "")
	s.Add(e1)

	e2 := NewEntry("openai", "/v1/chat/completions", "claude-sonnet-4-6", false, 1024)
	e2.SetAttempts([]Attempt{{AccountID: "a2", Status: 200}})
	e2.SetUsage(7, 3, 0, 0, 10)
	e2.Finish(200, "")
	s.Add(e2)

	streamTrue := true
	logs, total := s.Query(Filter{Stream: &streamTrue}, 10, 0)
	if total != 1 || len(logs) != 1 || logs[0].ID != e1.ID {
		t.Fatalf("stream filter: total=%d len=%d", total, len(logs))
	}

	logs, total = s.Query(Filter{Model: "sonnet"}, 10, 0)
	if total != 1 || logs[0].ID != e2.ID {
		t.Fatalf("model filter: total=%d", total)
	}

	logs, _ = s.Query(Filter{Q: "a@example"}, 10, 0)
	if len(logs) != 1 || logs[0].ID != e1.ID {
		t.Fatalf("q filter: %+v", logs)
	}
}

func TestStoreStatsAndCacheRate(t *testing.T) {
	s := NewStore(10, 1024)
	e := NewEntry("anthropic", "/v1/messages", "m", false, 1024)
	e.SetUsage(100, 50, 300, 0, 450)
	e.Finish(200, "")
	s.Add(e)

	st := s.Stats()
	if st.RPM != 1 || st.TPM != 450 {
		t.Fatalf("stats = %+v", st)
	}
	wantHit := 300.0 / 400.0
	if st.CacheHitRate < wantHit-0.001 || st.CacheHitRate > wantHit+0.001 {
		t.Fatalf("cache hit = %v, want %v", st.CacheHitRate, wantHit)
	}
}

func TestEntryFinishClassifiesAttempts(t *testing.T) {
	e := NewEntry("anthropic", "/v1/messages", "m", false, 1024)
	e.SetAttempts([]Attempt{
		{AccountID: "a1", Status: 500, Error: "upstream timeout", Retried: true},
		{AccountID: "a2", Status: 400, Error: "improperly formed request", Retried: false},
	})
	e.Finish(400, "upstream error: 400")
	if len(e.RetryCodes) != 1 || e.RetryCodes[0] != 500 {
		t.Fatalf("retry codes = %v", e.RetryCodes)
	}
	if len(e.NoRetryCodes) != 1 || e.NoRetryCodes[0] != 400 {
		t.Fatalf("no-retry codes = %v", e.NoRetryCodes)
	}
	if len(e.RetryErrors) != 1 || e.RetryErrors[0] != "upstream timeout" {
		t.Fatalf("retry errors = %v", e.RetryErrors)
	}
	if e.Success {
		t.Fatal("should not be success")
	}
}

func TestStoreRingEvictionAndPreview(t *testing.T) {
	s := NewStore(2, 16)
	for i := 0; i < 3; i++ {
		e := NewEntry("anthropic", "/v1/messages", "m", false, 16)
		e.SetRequest([]byte("0123456789012345678901234567890"))
		e.Finish(200, "")
		s.Add(e)
	}
	logs, total := s.Query(Filter{}, 10, 0)
	if total != 2 || len(logs) != 2 {
		t.Fatalf("ring: total=%d len=%d", total, len(logs))
	}
	if len(logs[0].RequestBody) > 40 {
		t.Fatalf("preview not truncated: %d", len(logs[0].RequestBody))
	}
}

func TestQueryOffsetAndNewestFirst(t *testing.T) {
	s := NewStore(10, 1024)
	var ids []string
	for i := 0; i < 3; i++ {
		e := NewEntry("anthropic", "/v1/messages", "m", false, 1024)
		e.Time = time.Now().Add(time.Duration(i) * time.Second)
		e.Finish(200, "")
		s.Add(e)
		ids = append(ids, e.ID)
	}
	logs, _ := s.Query(Filter{}, 1, 0)
	if len(logs) != 1 || logs[0].ID != ids[2] {
		t.Fatalf("newest first: %+v", logs)
	}
	logs, _ = s.Query(Filter{}, 1, 1)
	if len(logs) != 1 || logs[0].ID != ids[1] {
		t.Fatalf("offset: %+v", logs)
	}
}

func TestUpstreamCacheReportOverridesEstimate(t *testing.T) {
	e := &Entry{InputTokens: 500}
	e.SetEstimatedCache(300, 200)
	if !e.CacheEstimated || e.CacheReported {
		t.Fatalf("estimated flags = %v/%v", e.CacheEstimated, e.CacheReported)
	}
	e.SetCacheUsage(111, 222, true)
	if e.CacheReadTokens != 111 || e.CacheWriteTokens != 222 {
		t.Fatalf("cache = %d/%d, want 111/222", e.CacheReadTokens, e.CacheWriteTokens)
	}
	if !e.CacheReported || e.CacheEstimated {
		t.Fatalf("reported flags = %v/%v", e.CacheReported, e.CacheEstimated)
	}
	if e.TotalInputTokens() != 833 {
		t.Fatalf("total input = %d, want 833", e.TotalInputTokens())
	}
}

func TestUnreportedCacheDoesNotOverrideEstimate(t *testing.T) {
	e := &Entry{InputTokens: 500}
	e.SetEstimatedCache(300, 200)
	e.SetCacheUsage(0, 0, false)
	if e.CacheReadTokens != 300 || e.CacheWriteTokens != 200 || !e.CacheEstimated {
		t.Fatalf("estimate overwritten: %+v", e)
	}
}
