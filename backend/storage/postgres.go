package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Postgres 是 PostgreSQL 持久化后端。
// 账号/设置/密钥/模型/事件/统计写入 kiro_kv 表（JSONB），
// 使用日志写入 kiro_usage_logs 表（批量异步插入）。
type Postgres struct {
	pool *pgxpool.Pool
}

const pgSchema = `
CREATE TABLE IF NOT EXISTS kiro_kv (
    key        text PRIMARY KEY,
    value      jsonb NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS kiro_usage_logs (
    id   text PRIMARY KEY,
    time timestamptz NOT NULL,
    data jsonb NOT NULL
);
CREATE INDEX IF NOT EXISTS kiro_usage_logs_time_idx ON kiro_usage_logs (time DESC);
`

// OpenPostgres 连接并初始化 PostgreSQL。启动时短暂重试，便于容器编排时等待数据库就绪。
func OpenPostgres(ctx context.Context, dsn string, maxConns int) (*Postgres, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse DATABASE_URL: %w", err)
	}
	if maxConns > 0 {
		cfg.MaxConns = int32(maxConns)
	}
	if cfg.MaxConns < 4 {
		cfg.MinConns = 1
	} else {
		cfg.MinConns = 4
	}
	cfg.MaxConnIdleTime = 10 * time.Minute
	cfg.MaxConnLifetime = time.Hour
	cfg.HealthCheckPeriod = 30 * time.Second
	if cfg.ConnConfig.ConnectTimeout == 0 {
		cfg.ConnConfig.ConnectTimeout = 10 * time.Second
	}

	var pool *pgxpool.Pool
	var lastErr error
	for attempt := 1; attempt <= 5; attempt++ {
		pool, err = pgxpool.NewWithConfig(ctx, cfg)
		if err != nil {
			lastErr = err
		} else {
			pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			lastErr = pool.Ping(pingCtx)
			cancel()
			if lastErr == nil {
				break
			}
			pool.Close()
			pool = nil
		}
		if attempt < 5 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(3 * time.Second):
			}
		}
	}
	if pool == nil {
		return nil, fmt.Errorf("connect postgres: %w", lastErr)
	}

	migCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if _, err := pool.Exec(migCtx, pgSchema); err != nil {
		pool.Close()
		return nil, fmt.Errorf("migrate postgres: %w", err)
	}
	log.Printf(`{"level":"info","msg":"postgres connected","max_conns":%d}`, cfg.MaxConns)
	return &Postgres{pool: pool}, nil
}

func (p *Postgres) Load(key string, dest interface{}) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var raw []byte
	err := p.pool.QueryRow(ctx, `SELECT value FROM kiro_kv WHERE key = $1`, key).Scan(&raw)
	if err != nil {
		if err == pgx.ErrNoRows {
			return false, nil
		}
		return false, err
	}
	if err := json.Unmarshal(raw, dest); err != nil {
		return false, err
	}
	return true, nil
}

func (p *Postgres) Save(key string, value interface{}) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err = p.pool.Exec(ctx, `
		INSERT INTO kiro_kv (key, value, updated_at) VALUES ($1, $2::jsonb, now())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`,
		key, string(data))
	return err
}

func (p *Postgres) Close() error {
	p.pool.Close()
	return nil
}

// Ping 用于健康检查/诊断。
func (p *Postgres) Ping(ctx context.Context) error {
	return p.pool.Ping(ctx)
}

type usageRow struct {
	id   string
	at   time.Time
	data []byte
}

// PGUsageSink 把使用日志异步批量写入 PostgreSQL，避免日志写盘拖慢请求。
type PGUsageSink struct {
	db        *Postgres
	ch        chan usageRow
	done      chan struct{}
	closeOnce sync.Once
	wg        sync.WaitGroup
	closed    int32
	dropped   int64
}

const (
	usageBatchSize     = 500
	usageFlushInterval = 400 * time.Millisecond
	usageQueueSize     = 65536
)

// NewPGUsageSink 创建日志写入器。
// retentionDays 控制整条日志的保留时间，bodyRetentionHours 控制请求/响应体的保留时间；
// 正文通常是日志体积的主要来源，单独缩短可以显著降低高 RPM 下的磁盘增长。
func NewPGUsageSink(db *Postgres, retentionDays, bodyRetentionHours int) *PGUsageSink {
	if retentionDays <= 0 {
		retentionDays = 7
	}
	if bodyRetentionHours <= 0 {
		bodyRetentionHours = 24
	}
	s := &PGUsageSink{
		db:   db,
		ch:   make(chan usageRow, usageQueueSize),
		done: make(chan struct{}),
	}
	s.wg.Add(1)
	go s.run()
	s.wg.Add(1)
	go s.cleanupLoop(time.Duration(retentionDays)*24*time.Hour, time.Duration(bodyRetentionHours)*time.Hour)
	return s
}

// Load 返回最近 limit 条日志，按时间从旧到新排列。
func (s *PGUsageSink) Load(limit int) ([][]byte, error) {
	if limit <= 0 {
		limit = 2000
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	rows, err := s.db.pool.Query(ctx, `
		SELECT data FROM (
			SELECT data, time FROM kiro_usage_logs ORDER BY time DESC LIMIT $1
		) t ORDER BY time ASC`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([][]byte, 0, limit)
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		out = append(out, raw)
	}
	return out, rows.Err()
}

// Append 非阻塞入队；队列满时丢弃并计数，保证请求路径不被日志拖垮。
func (s *PGUsageSink) Append(row []byte) error {
	if atomic.LoadInt32(&s.closed) != 0 {
		return nil
	}
	var meta struct {
		ID   string    `json:"id"`
		Time time.Time `json:"time"`
	}
	if err := json.Unmarshal(row, &meta); err != nil || meta.ID == "" {
		return nil
	}
	at := meta.Time
	if at.IsZero() {
		at = time.Now().UTC()
	}
	select {
	case s.ch <- usageRow{id: meta.ID, at: at, data: row}:
	default:
		n := atomic.AddInt64(&s.dropped, 1)
		if n == 1 || n%1000 == 0 {
			log.Printf(`{"level":"warn","msg":"usage log queue full, dropping","dropped":%d}`, n)
		}
	}
	return nil
}

func (s *PGUsageSink) run() {
	defer s.wg.Done()
	ticker := time.NewTicker(usageFlushInterval)
	defer ticker.Stop()
	batch := make([]usageRow, 0, usageBatchSize)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		s.insert(batch)
		batch = batch[:0]
	}
	for {
		select {
		case row := <-s.ch:
			batch = append(batch, row)
			if len(batch) >= usageBatchSize {
				flush()
			}
		case <-ticker.C:
			flush()
		case <-s.done:
			for {
				select {
				case row := <-s.ch:
					batch = append(batch, row)
					if len(batch) >= usageBatchSize {
						flush()
					}
				default:
					flush()
					return
				}
			}
		}
	}
}

func (s *PGUsageSink) insert(batch []usageRow) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pgBatch := &pgx.Batch{}
	for _, r := range batch {
		pgBatch.Queue(`INSERT INTO kiro_usage_logs (id, time, data) VALUES ($1, $2, $3::jsonb) ON CONFLICT (id) DO NOTHING`,
			r.id, r.at, string(r.data))
	}
	br := s.db.pool.SendBatch(ctx, pgBatch)
	var firstErr error
	for range batch {
		if _, err := br.Exec(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	_ = br.Close()
	if firstErr != nil {
		log.Printf(`{"level":"warn","msg":"usage log insert failed","count":%d,"error":%q}`, len(batch), firstErr.Error())
	}
}

func (s *PGUsageSink) cleanupLoop(retention, bodyRetention time.Duration) {
	defer s.wg.Done()
	cleanup := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()

		// 先清掉过期请求/响应体，只保留调用元数据。
		bodyCutoff := time.Now().Add(-bodyRetention)
		if _, err := s.db.pool.Exec(ctx, `
			UPDATE kiro_usage_logs
			SET data = data - 'request_body' - 'response_body'
			WHERE time < $1 AND (data ? 'request_body' OR data ? 'response_body')`, bodyCutoff); err != nil {
			log.Printf(`{"level":"warn","msg":"usage body cleanup failed","error":%q}`, err.Error())
		}

		cutoff := time.Now().Add(-retention)
		if _, err := s.db.pool.Exec(ctx, `DELETE FROM kiro_usage_logs WHERE time < $1`, cutoff); err != nil {
			log.Printf(`{"level":"warn","msg":"usage log cleanup failed","error":%q}`, err.Error())
		}
	}
	cleanup()
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			cleanup()
		case <-s.done:
			return
		}
	}
}

func (s *PGUsageSink) Clear() error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := s.db.pool.Exec(ctx, `TRUNCATE kiro_usage_logs`)
	return err
}

func (s *PGUsageSink) Close() error {
	s.closeOnce.Do(func() {
		atomic.StoreInt32(&s.closed, 1)
		close(s.done)
		s.wg.Wait()
	})
	return nil
}
