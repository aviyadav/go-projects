// persistence.go: Step 2 from the article — durable state in a DATABASE.
//
// The engine talks to a *sql.DB through a small Store. Two backends are
// supported, chosen by config.json (see config.go):
//
//	"sqlite"   → modernc.org/sqlite  (pure Go, zero setup — the default)
//	"postgres" → github.com/jackc/pgx/v5 stdlib driver
//
// Schema (both dialects; only placeholder syntax differs):
//
//	orders(id TEXT PK, amount REAL, status TEXT, created_at TEXT,
//	       attempts INT, last_error TEXT)
//	steps(order_id TEXT, name TEXT, completed BOOL, error TEXT,
//	      started_at TEXT, finished_at TEXT, PK(order_id, name))
//
// Times are stored as RFC3339Nano text — portable across both engines.
// Steps live in their own table so each checkpoint updates only what
// changed, and the engine's API is unchanged for runner.go.
//
// The package-level SaveWorkflowState / LoadWorkflowState wrappers keep the
// article's original signatures; tests swap in a temp-file SQLite store
// via SetStore.
package main

import (
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // registers driver "pgx"
	_ "modernc.org/sqlite"             // registers driver "sqlite"
)

// Store is a database-backed workflow-state store.
type Store struct {
	db     *sql.DB
	driver string // "sqlite" or "postgres"
	ph     string // placeholder prefix: "?" (sqlite) or "$" (postgres)
}

// OpenStore opens the database for cfg and creates the schema if needed.
func OpenStore(cfg *Config) (*Store, error) {
	var db *sql.DB
	var err error
	ph := "?"

	switch cfg.Driver {
	case "sqlite":
		// _pragma=journal_mode(WAL): crash-safe; busy_timeout avoids
		// "database is locked" when writes overlap.
		dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)", cfg.Path)
		db, err = sql.Open("sqlite", dsn)
	case "postgres":
		db, err = sql.Open("pgx", cfg.DSN)
		ph = "$"
	default:
		return nil, fmt.Errorf("unsupported driver %q", cfg.Driver)
	}
	if err != nil {
		return nil, fmt.Errorf("opening %s database: %w", cfg.Driver, err)
	}
	db.SetMaxOpenConns(1) // SQLite: single writer. Harmless for Postgres here.

	s := &Store{db: db, driver: cfg.Driver, ph: ph}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("creating schema: %w", err)
	}
	fmt.Printf("🗄️  Connected to %s database\n", cfg.Driver)
	return s, nil
}

// Close releases the database connection.
func (s *Store) Close() error { return s.db.Close() }

// ClearAll deletes every row (used by main for a clean demo run, and by tests).
func (s *Store) ClearAll() error {
	for _, q := range []string{"DELETE FROM steps", "DELETE FROM orders"} {
		if _, err := s.db.Exec(q); err != nil {
			return fmt.Errorf("clearing state: %w", err)
		}
	}
	return nil
}

func (s *Store) migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS orders (
			id         TEXT PRIMARY KEY,
			amount     REAL NOT NULL,
			status     TEXT NOT NULL,
			created_at TEXT NOT NULL,
			attempts   INTEGER NOT NULL,
			last_error TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS steps (
			order_id    TEXT NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
			name        TEXT NOT NULL,
			completed   INTEGER NOT NULL,
			error       TEXT NOT NULL,
			started_at  TEXT NOT NULL,
			finished_at TEXT NOT NULL,
			PRIMARY KEY (order_id, name)
		)`,
	}
	for _, q := range stmts {
		if _, err := s.db.Exec(q); err != nil {
			return err
		}
	}
	return nil
}

// phN returns the Nth placeholder, e.g. "?" or "$3".
func (s *Store) phN(n int) string {
	if s.ph == "$" {
		return fmt.Sprintf("$%d", n)
	}
	return "?"
}

// Save upserts the order and every step in a single transaction, so a
// checkpoint is all-or-nothing (no half-written state after a crash).
func (s *Store) Save(order *Order) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("beginning save transaction: %w", err)
	}
	defer tx.Rollback() // no-op after a successful Commit

	upsertOrder := fmt.Sprintf(
		`INSERT INTO orders(id, amount, status, created_at, attempts, last_error)
		 VALUES (%s,%s,%s,%s,%s,%s)
		 ON CONFLICT(id) DO UPDATE SET amount=excluded.amount, status=excluded.status,
		   created_at=excluded.created_at, attempts=excluded.attempts, last_error=excluded.last_error`,
		s.phN(1), s.phN(2), s.phN(3), s.phN(4), s.phN(5), s.phN(6))
	if _, err := tx.Exec(upsertOrder, order.ID, order.Amount, order.Status,
		order.CreatedAt.UTC().Format(time.RFC3339Nano), order.Attempts, order.LastError); err != nil {
		return fmt.Errorf("saving order %s: %w", order.ID, err)
	}

	upsertStep := fmt.Sprintf(
		`INSERT INTO steps(order_id, name, completed, error, started_at, finished_at)
		 VALUES (%s,%s,%s,%s,%s,%s)
		 ON CONFLICT(order_id, name) DO UPDATE SET completed=excluded.completed,
		   error=excluded.error, started_at=excluded.started_at, finished_at=excluded.finished_at`,
		s.phN(1), s.phN(2), s.phN(3), s.phN(4), s.phN(5), s.phN(6))
	for name, st := range order.Steps {
		completed := 0
		if st.Completed {
			completed = 1
		}
		if _, err := tx.Exec(upsertStep, order.ID, name, completed, st.Error,
			st.StartedAt.UTC().Format(time.RFC3339Nano),
			st.FinishedAt.UTC().Format(time.RFC3339Nano)); err != nil {
			return fmt.Errorf("saving step %s of order %s: %w", name, order.ID, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing save for order %s: %w", order.ID, err)
	}
	fmt.Printf("💾 Saved state for Order %s (%s)\n", order.ID, s.driver)
	return nil
}

// parseTime converts stored RFC3339Nano text back to time.Time. It accepts
// both string and time.Time driver values (Postgres may return time.Time
// for some column types), so one code path serves both backends.
func parseTime(v any) (time.Time, error) {
	switch t := v.(type) {
	case time.Time:
		return t, nil
	case string:
		return time.Parse(time.RFC3339Nano, t)
	default:
		return time.Time{}, fmt.Errorf("unexpected time value %T", v)
	}
}

// Load fetches one order plus all its steps.
func (s *Store) Load(orderID string) (*Order, error) {
	var o Order
	var createdAt any
	err := s.db.QueryRow(
		fmt.Sprintf(`SELECT id, amount, status, created_at, attempts, last_error
		           FROM orders WHERE id = %s`, s.phN(1)), orderID).
		Scan(&o.ID, &o.Amount, &o.Status, &createdAt, &o.Attempts, &o.LastError)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("workflow state for order %s not found", orderID)
	}
	if err != nil {
		return nil, fmt.Errorf("loading order %s: %w", orderID, err)
	}
	if o.CreatedAt, err = parseTime(createdAt); err != nil {
		return nil, fmt.Errorf("parsing created_at of order %s: %w", orderID, err)
	}

	o.Steps = make(map[string]StepState)
	rows, err := s.db.Query(
		fmt.Sprintf(`SELECT name, completed, error, started_at, finished_at
		           FROM steps WHERE order_id = %s`, s.phN(1)), orderID)
	if err != nil {
		return nil, fmt.Errorf("loading steps for order %s: %w", orderID, err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var st StepState
		var completed int
		var startedAt, finishedAt any
		if err := rows.Scan(&name, &completed, &st.Error, &startedAt, &finishedAt); err != nil {
			return nil, fmt.Errorf("scanning step of order %s: %w", orderID, err)
		}
		if st.StartedAt, err = parseTime(startedAt); err != nil {
			return nil, fmt.Errorf("parsing started_at of step %s: %w", name, err)
		}
		if st.FinishedAt, err = parseTime(finishedAt); err != nil {
			return nil, fmt.Errorf("parsing finished_at of step %s: %w", name, err)
		}
		st.Completed = completed != 0
		o.Steps[name] = st
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading steps for order %s: %w", orderID, err)
	}
	fmt.Printf("📦 Loaded state for Order %s (%s)\n", o.ID, s.driver)
	return &o, nil
}

// ---------------------------------------------------------------------------
// Package-level API (same signatures as the article's file-based version).
// main() wires the real store at startup; tests install a temp store.
// ---------------------------------------------------------------------------

var (
	activeStore *Store
	storeMu     sync.RWMutex
)

// SetStore installs the store used by SaveWorkflowState/LoadWorkflowState.
func SetStore(s *Store) {
	storeMu.Lock()
	defer storeMu.Unlock()
	activeStore = s
}

func store() *Store {
	storeMu.RLock()
	defer storeMu.RUnlock()
	return activeStore
}

// SaveWorkflowState persists the order's current state to the database.
func SaveWorkflowState(order *Order) error {
	s := store()
	if s == nil {
		return errors.New("database not initialized: call OpenStore + SetStore first")
	}
	return s.Save(order)
}

// LoadWorkflowState restores an order's state from the database.
func LoadWorkflowState(orderID string) (*Order, error) {
	s := store()
	if s == nil {
		return nil, errors.New("database not initialized: call OpenStore + SetStore first")
	}
	return s.Load(orderID)
}
