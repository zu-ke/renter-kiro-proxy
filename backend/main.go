package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"kiro-proxy/api"
	"kiro-proxy/config"
	"kiro-proxy/pool"
)

func main() {
	cfg := config.Load()

	log.SetFlags(0)
	log.SetOutput(os.Stderr)

	p := pool.NewPool(cfg.KiroVersion)

	if cfg.SettingsFile != "" {
		if err := p.LoadSettings(cfg.SettingsFile); err != nil {
			log.Printf(`{"level":"warn","msg":"failed to load settings","error":%q}`, err.Error())
		}
	}

	if cfg.AccountsFile != "" {
		if err := p.LoadFile(cfg.AccountsFile); err != nil {
			log.Printf(`{"level":"warn","msg":"failed to load accounts file","error":%q}`, err.Error())
		}
	}

	srv := api.NewServer(cfg, p)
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

	log.Printf(`{"level":"info","msg":"server stopped"}`)
}
