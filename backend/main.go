package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"renter-kiro-proxy/api"
	"renter-kiro-proxy/config"
	"renter-kiro-proxy/pool"
	"renter-kiro-proxy/storage"
)

func main() {
	cfg := config.Load()

	log.SetFlags(0)
	log.SetOutput(os.Stderr)

	p := pool.NewPool(cfg.KiroVersion)

	var kv storage.KV
	var pg *storage.Postgres
	if cfg.DatabaseURL != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		db, err := storage.OpenPostgres(ctx, cfg.DatabaseURL, cfg.DBMaxConns)
		cancel()
		if err != nil {
			log.Fatalf(`{"level":"fatal","msg":"postgres unavailable","error":%q}`, err.Error())
		}
		pg = db
		kv = db
		migrateFileState(pg, cfg)
		log.Printf(`{"level":"info","msg":"storage backend","backend":"postgres"}`)
	} else {
		kv = storage.NewFileKV(map[string]string{
			"accounts": cfg.AccountsFile,
			"settings": cfg.SettingsFile,
			"apikeys":  cfg.APIKeysFile,
			"models":   cfg.ModelsFile,
			"events":   cfg.EventsFile,
			"stats":    cfg.StatsFile,
		})
		log.Printf(`{"level":"info","msg":"storage backend","backend":"files"}`)
	}

	p.SetKV(kv)
	if err := p.LoadState(); err != nil {
		log.Printf(`{"level":"warn","msg":"failed to load state","error":%q}`, err.Error())
	}

	srv := api.NewServerWithKV(cfg, p, kv)

	if pg != nil {
		sink := storage.NewPGUsageSink(pg, cfg.UsageRetentionDays, cfg.UsageBodyRetentionHours)
		if err := srv.EnableLogSink(sink); err != nil {
			log.Printf(`{"level":"warn","msg":"failed to load usage logs from postgres","error":%q}`, err.Error())
		}
	} else if err := srv.EnableLogFile(cfg.LogFile, cfg.LogMaxMB); err != nil {
		log.Printf(`{"level":"warn","msg":"failed to open usage log","error":%q}`, err.Error())
	}

	handler := srv.NewRouter()

	httpServer := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		log.Printf(`{"level":"info","msg":"server starting","port":%q,"accounts":%d}`, cfg.Port, p.Size())
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf(`{"level":"fatal","msg":"server failed","error":%q}`, err.Error())
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Printf(`{"level":"info","msg":"shutting down"}`)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(ctx); err != nil {
		log.Printf(`{"level":"error","msg":"shutdown error","error":%q}`, err.Error())
	}

	// 退出前把账号状态、统计、事件与日志全部落盘。
	p.Flush()
	if err := srv.Close(); err != nil {
		log.Printf(`{"level":"warn","msg":"close logs failed","error":%q}`, err.Error())
	}
	if err := kv.Close(); err != nil {
		log.Printf(`{"level":"warn","msg":"close storage failed","error":%q}`, err.Error())
	}

	log.Printf(`{"level":"info","msg":"server stopped"}`)
}

// migrateFileState 在首次启用 PostgreSQL 时，把已有的 JSON 文件状态导入数据库，
// 避免升级后账号、密钥、模型白名单突然“消失”。已存在的 key 不会被覆盖。
func migrateFileState(kv storage.KV, cfg *config.Config) {
	files := []struct {
		key  string
		path string
	}{
		{"accounts", cfg.AccountsFile},
		{"settings", cfg.SettingsFile},
		{"apikeys", cfg.APIKeysFile},
		{"models", cfg.ModelsFile},
		{"events", cfg.EventsFile},
		{"stats", cfg.StatsFile},
	}
	for _, f := range files {
		if f.path == "" {
			continue
		}
		var probe json.RawMessage
		if ok, err := kv.Load(f.key, &probe); err == nil && ok {
			continue
		}
		data, err := os.ReadFile(f.path)
		if err != nil || len(data) == 0 || !json.Valid(data) {
			continue
		}
		if err := kv.Save(f.key, json.RawMessage(data)); err != nil {
			log.Printf(`{"level":"warn","msg":"migrate state failed","key":%q,"error":%q}`, f.key, err.Error())
			continue
		}
		log.Printf(`{"level":"info","msg":"state migrated to postgres","key":%q}`, f.key)
	}
}
