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
