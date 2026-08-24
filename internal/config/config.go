package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Address          string
	DatabasePath     string
	BootstrapDemo    bool
	SessionTTL       time.Duration
	WorkerPoll       time.Duration
	WorkerLease      time.Duration
	WorkerMaxAttempt int
	ShutdownTimeout  time.Duration
}

func Load() (Config, error) {
	cfg := Config{
		Address:          envOr("ENVIRO_ADDR", ":8080"),
		DatabasePath:     envOr("ENVIRO_DATABASE_PATH", "./data/enviro.db"),
		BootstrapDemo:    false,
		SessionTTL:       8 * time.Hour,
		WorkerPoll:       250 * time.Millisecond,
		WorkerLease:      30 * time.Second,
		WorkerMaxAttempt: 5,
		ShutdownTimeout:  10 * time.Second,
	}

	var err error
	if cfg.SessionTTL, err = durationEnv("ENVIRO_SESSION_TTL", cfg.SessionTTL); err != nil {
		return Config{}, err
	}
	if cfg.WorkerPoll, err = durationEnv("ENVIRO_WORKER_POLL", cfg.WorkerPoll); err != nil {
		return Config{}, err
	}
	if cfg.WorkerLease, err = durationEnv("ENVIRO_WORKER_LEASE", cfg.WorkerLease); err != nil {
		return Config{}, err
	}
	if cfg.ShutdownTimeout, err = durationEnv("ENVIRO_SHUTDOWN_TIMEOUT", cfg.ShutdownTimeout); err != nil {
		return Config{}, err
	}
	if cfg.WorkerMaxAttempt, err = intEnv("ENVIRO_WORKER_MAX_ATTEMPTS", cfg.WorkerMaxAttempt); err != nil {
		return Config{}, err
	}
	if cfg.BootstrapDemo, err = boolEnv("ENVIRO_BOOTSTRAP_DEMO", false); err != nil {
		return Config{}, err
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c Config) Validate() error {
	if strings.TrimSpace(c.Address) == "" {
		return errors.New("listen address is required")
	}
	if strings.TrimSpace(c.DatabasePath) == "" {
		return errors.New("database path is required")
	}
	if c.SessionTTL <= 0 {
		return errors.New("session ttl must be positive")
	}
	if c.WorkerPoll <= 0 || c.WorkerLease <= 0 {
		return errors.New("worker poll and lease must be positive")
	}
	if c.WorkerMaxAttempt < 1 || c.WorkerMaxAttempt > 100 {
		return errors.New("worker max attempts must be between 1 and 100")
	}
	if c.ShutdownTimeout <= 0 {
		return errors.New("shutdown timeout must be positive")
	}
	return nil
}

func envOr(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok {
		return strings.TrimSpace(value)
	}
	return fallback
}

func durationEnv(key string, fallback time.Duration) (time.Duration, error) {
	raw, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(raw) == "" {
		return fallback, nil
	}
	value, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("parse %s: %w", key, err)
	}
	return value, nil
}

func intEnv(key string, fallback int) (int, error) {
	raw, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(raw) == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("parse %s: %w", key, err)
	}
	return value, nil
}

func boolEnv(key string, fallback bool) (bool, error) {
	raw, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(raw) == "" {
		return fallback, nil
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("parse %s: %w", key, err)
	}
	return value, nil
}
