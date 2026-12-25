package config

import (
	"os"
	"strconv"
)

type Config struct {
	Addr         string
	DBPath       string
	WebDir       string
	MaxFileBytes int64
	Workers      int
	Version      string
}

func Default() Config {
	return Config{
		Addr:         env("REPOMIND_ADDR", ":8080"),
		DBPath:       env("REPOMIND_DB", "repomind.db"),
		WebDir:       env("REPOMIND_WEB_DIR", "web/dist"),
		MaxFileBytes: envInt64("REPOMIND_MAX_FILE_BYTES", 2<<20),
		Workers:      envInt("REPOMIND_WORKERS", 4),
		Version:      "0.1.0",
	}
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return fallback
}

func envInt64(key string, fallback int64) int64 {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			return n
		}
	}
	return fallback
}
