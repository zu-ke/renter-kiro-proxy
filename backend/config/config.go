package config

import (
	"log"
	"os"
	"strconv"
)

type Config struct {
	ProxyAPIKey  string
	Port         string
	AccountsFile string
	ModelsFile   string
	SettingsFile string
	APIKeysFile  string
	LogLevel     string
	KiroVersion  string
	StaticDir    string
	LogLimit     int
	LogBodyLimit int

	// 持久化
	DatabaseURL             string
	DBMaxConns              int
	LogFile                 string
	LogMaxMB                int
	EventsFile              string
	StatsFile               string
	UsageRetentionDays      int
	UsageBodyRetentionHours int
}

func Load() *Config {
	cfg := &Config{
		ProxyAPIKey:  os.Getenv("PROXY_API_KEY"),
		Port:         getEnv("PORT", "8080"),
		AccountsFile: os.Getenv("ACCOUNTS_FILE"),
		ModelsFile:   getEnv("MODELS_FILE", "/app/data/models.json"),
		SettingsFile: getEnv("SETTINGS_FILE", "/app/data/settings.json"),
		APIKeysFile:  getEnv("APIKEYS_FILE", "/app/data/apikeys.json"),
		LogLevel:     getEnv("LOG_LEVEL", "info"),
		KiroVersion:  getEnv("KIRO_VERSION", "1.0.0"),
		StaticDir:    getEnv("STATIC_DIR", "./static"),
		LogLimit:     GetInt("LOG_LIMIT", 2000),
		LogBodyLimit: GetInt("LOG_BODY_LIMIT", 16384),

		DatabaseURL:             os.Getenv("DATABASE_URL"),
		DBMaxConns:              GetInt("DB_MAX_CONNS", 20),
		LogFile:                 os.Getenv("LOG_FILE"),
		LogMaxMB:                GetInt("LOG_MAX_MB", 256),
		EventsFile:              os.Getenv("EVENTS_FILE"),
		StatsFile:               os.Getenv("STATS_FILE"),
		UsageRetentionDays:      GetInt("USAGE_RETENTION_DAYS", 7),
		UsageBodyRetentionHours: GetInt("USAGE_BODY_RETENTION_HOURS", 24),
	}
	if cfg.LogFile == "" {
		cfg.LogFile = "/app/data/usage.jsonl"
	}
	if cfg.EventsFile == "" {
		cfg.EventsFile = "/app/data/events.json"
	}
	if cfg.StatsFile == "" {
		cfg.StatsFile = "/app/data/stats.json"
	}
	if cfg.ProxyAPIKey == "" {
		log.Fatal("PROXY_API_KEY environment variable is required")
	}
	return cfg
}

func getEnv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func GetInt(key string, def int) int {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}
