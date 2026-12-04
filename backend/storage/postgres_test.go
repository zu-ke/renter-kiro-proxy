package storage

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// 需要真实 PostgreSQL：TEST_DATABASE_URL=postgres://user:pass@host:5432/db?sslmode=disable
func openTestPG(t *testing.T) *Postgres {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db, err := OpenPostgres(ctx, dsn, 4)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return db
}

func TestPostgresKVRoundTrip(t *testing.T) {
	db := openTestPG(t)
	defer db.Close()

	key := fmt.Sprintf("test-%d", time.Now().UnixNano())
	want := map[string]interface{}{"name": "kiro", "count": float64(3)}
	if err := db.Save(key, want); err != nil {
		t.Fatalf("save: %v", err)
	}
	var got map[string]interface{}
	ok, err := db.Load(key, &got)
	if err != nil || !ok {
		t.Fatalf("load: ok=%v err=%v", ok, err)
	}
	if got["name"] != "kiro" || got["count"] != float64(3) {
		t.Fatalf("got %+v", got)
	}
	// 覆盖写入。
	if err := db.Save(key, map[string]string{"name": "updated"}); err != nil {
		t.Fatalf("overwrite: %v", err)
	}
	var got2 map[string]string
	if ok, err := db.Load(key, &got2); err != nil || !ok || got2["name"] != "updated" {
		t.Fatalf("after overwrite: ok=%v err=%v got=%+v", ok, err, got2)
	}
}

func TestPostgresUsageSink(t *testing.T) {
	db := openTestPG(t)
	defer db.Close()

	sink := NewPGUsageSink(db, 1, 1)
	id := fmt.Sprintf("log-%d", time.Now().UnixNano())
	row := fmt.Sprintf(`{"id":%q,"time":%q,"protocol":"anthropic","success":true,"stream":true,"total_tokens":12}`,
		id, time.Now().UTC().Format(time.RFC3339Nano))
	if err := sink.Append([]byte(row)); err != nil {
		t.Fatalf("append: %v", err)
	}
	if err := sink.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	rows, err := sink.Load(100)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	found := false
	for _, r := range rows {
		if len(r) > 0 && containsID(r, id) {
			found = true
		}
	}
	if !found {
		t.Fatalf("row %s not found in %d rows", id, len(rows))
	}
	if err := sink.Clear(); err != nil {
		t.Fatalf("clear: %v", err)
	}
	rows, err = sink.Load(10)
	if err != nil {
		t.Fatalf("load after clear: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("cleared table still has %d rows", len(rows))
	}
}

func containsID(data []byte, id string) bool {
	return strings.Contains(string(data), id)
}
