// config.go: loads database settings from config.json (or sane defaults).
//
// config.json example (SQLite — the default, zero-setup option):
//
//	{ "driver": "sqlite", "path": "workflow.db" }
//
// config.json example (PostgreSQL):
//
//	{ "driver": "postgres",
//	  "dsn": "postgres://user:password@localhost:5432/workflowdb?sslmode=disable" }
//
// The DATABASE_URL environment variable overrides config.json entirely.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// Config holds everything needed to open the database.
type Config struct {
	Driver string `json:"driver"` // "sqlite" (default) or "postgres"
	Path   string `json:"path"`   // SQLite file path (sqlite only)
	DSN    string `json:"dsn"`    // connection string (postgres only)
}

// LoadConfig reads config.json if present; otherwise returns SQLite defaults.
// DATABASE_URL (postgres://...) or DATABASE_PATH (sqlite file) override the file.
func LoadConfig(path string) (*Config, error) {
	cfg := &Config{Driver: "sqlite", Path: "workflow.db"}

	if data, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(data, cfg); err != nil {
			return nil, fmt.Errorf("parsing %s: %w", path, err)
		}
		if cfg.Driver == "" {
			cfg.Driver = "sqlite"
		}
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	// else: file missing → keep defaults (SQLite).

	if v := os.Getenv("DATABASE_URL"); v != "" {
		cfg.Driver, cfg.DSN = "postgres", v
	}
	if v := os.Getenv("DATABASE_PATH"); v != "" {
		cfg.Driver, cfg.Path = "sqlite", v
	}

	switch strings.ToLower(cfg.Driver) {
	case "sqlite", "":
		cfg.Driver = "sqlite"
		if cfg.Path == "" {
			cfg.Path = "workflow.db"
		}
	case "postgres", "postgresql":
		cfg.Driver = "postgres"
		if cfg.DSN == "" {
			cfg.DSN = "postgres://localhost:5432/workflowdb?sslmode=disable"
		}
	default:
		return nil, fmt.Errorf("unknown driver %q in config: use \"sqlite\" or \"postgres\"", cfg.Driver)
	}
	return cfg, nil
}
