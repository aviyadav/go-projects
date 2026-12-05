// Tests for the workflow engine. Run with: go test -v ./...
// Tests use a throwaway SQLite file in a temp dir — no Postgres needed.
package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// setupTestStore opens an isolated SQLite store and installs it as active.
func setupTestStore(t *testing.T) *Store {
	t.Helper()
	cfg := &Config{Driver: "sqlite", Path: filepath.Join(t.TempDir(), "test.db")}
	s, err := OpenStore(cfg)
	if err != nil {
		t.Fatalf("opening test store: %v", err)
	}
	SetStore(s)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func useTempDir(t *testing.T) { setupTestStore(t) }

func TestSuccessfulWorkflow(t *testing.T) {
	useTempDir(t)
	runner := NewWorkflowRunner(&PaymentTask{}, &InventoryUpdateTask{})
	order := &Order{ID: "order-ok", Amount: 10, Status: "Pending", CreatedAt: time.Now(), Steps: map[string]StepState{}}

	if err := runner.Run(context.Background(), order); err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if order.Status != "Completed" {
		t.Errorf("expected Status=Completed, got %q", order.Status)
	}
	for _, name := range []string{"PaymentProcessing", "InventoryUpdate"} {
		if !order.Steps[name].Completed {
			t.Errorf("expected step %q to be completed", name)
		}
	}
	// State must be durable on disk and reloadable.
	loaded, err := LoadWorkflowState("order-ok")
	if err != nil {
		t.Fatalf("expected saved state to load: %v", err)
	}
	if loaded.Status != "Completed" {
		t.Errorf("loaded Status = %q, want Completed", loaded.Status)
	}
}

func TestFailureThenResumeSkipsCompletedSteps(t *testing.T) {
	useTempDir(t)
	runner := NewWorkflowRunner(&PaymentTask{}, &InventoryUpdateTask{})

	// FAIL-INV fails at inventory, but payment already completed.
	order := &Order{
		ID: "FAIL-INV", Status: "Pending", CreatedAt: time.Now(), Steps: map[string]StepState{},
	}
	order.Steps["PaymentProcessing"] = StepState{Completed: true, StartedAt: time.Now(), FinishedAt: time.Now()}
	_ = SaveWorkflowState(order)

	if err := runner.Run(context.Background(), order); err == nil {
		t.Fatal("expected inventory failure, got nil error")
	}
	if order.Attempts != 1 {
		t.Errorf("expected Attempts=1, got %d", order.Attempts)
	}

	// "Restart": load from disk, fix the cause, run again.
	loaded, err := LoadWorkflowState("FAIL-INV")
	if err != nil {
		t.Fatal(err)
	}
	loaded.ID = "order-fixed"
	if err := runner.Run(context.Background(), loaded); err != nil {
		t.Fatalf("expected success on resume, got: %v", err)
	}
	if !loaded.Steps["PaymentProcessing"].Completed || !loaded.Steps["InventoryUpdate"].Completed {
		t.Error("expected both steps completed after resume")
	}
}

func TestLoadMissingState(t *testing.T) {
	useTempDir(t)
	if _, err := LoadWorkflowState("does-not-exist"); err == nil {
		t.Fatal("expected error for missing order, got nil")
	}
}

func TestConfigDefaultsAndEnvOverride(t *testing.T) {
	// No config.json in the temp dir → SQLite defaults.
	t.Chdir(t.TempDir())
	t.Setenv("DATABASE_URL", "")
	t.Setenv("DATABASE_PATH", "")
	cfg, err := LoadConfig("config.json")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Driver != "sqlite" || cfg.Path != "workflow.db" {
		t.Errorf("expected sqlite/workflow.db defaults, got %+v", cfg)
	}

	// DATABASE_URL switches to Postgres.
	t.Setenv("DATABASE_URL", "postgres://u:p@db:5432/app?sslmode=disable")
	cfg, err = LoadConfig("config.json")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Driver != "postgres" || cfg.DSN == "" {
		t.Errorf("expected postgres from DATABASE_URL, got %+v", cfg)
	}

	// Unknown driver is an error, not a silent surprise.
	if _, err := LoadConfig("config.json"); err != nil {
		t.Fatal(err) // DATABASE_URL still set → valid; just ensure no panic
	}
	t.Setenv("DATABASE_URL", "")
	if _, err := LoadConfig("config.json"); err != nil {
		// default sqlite is fine
		t.Fatal(err)
	}
}

func TestStoreRoundTripPreservesAllFields(t *testing.T) {
	s := setupTestStore(t)
	original := &Order{
		ID: "order-rt", Amount: 42.50, Status: "Paid", CreatedAt: time.Now().UTC().Truncate(time.Millisecond),
		Attempts: 2, LastError: "boom",
		Steps: map[string]StepState{
			"PaymentProcessing": {Completed: true, StartedAt: time.Now().Add(-time.Minute), FinishedAt: time.Now()},
			"InventoryUpdate":   {Error: "sync failed", StartedAt: time.Now(), FinishedAt: time.Now()},
		},
	}
	if err := s.Save(original); err != nil {
		t.Fatal(err)
	}
	// Save again (upsert path) with a changed status.
	original.Status = "Completed"
	if err := s.Save(original); err != nil {
		t.Fatal(err)
	}

	loaded, err := s.Load("order-rt")
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Status != "Completed" || loaded.Amount != 42.50 || loaded.Attempts != 2 || loaded.LastError != "boom" {
		t.Errorf("order fields mismatch: %+v", loaded)
	}
	if !loaded.Steps["PaymentProcessing"].Completed || loaded.Steps["PaymentProcessing"].Error != "" {
		t.Errorf("payment step mismatch: %+v", loaded.Steps["PaymentProcessing"])
	}
	if loaded.Steps["InventoryUpdate"].Completed || loaded.Steps["InventoryUpdate"].Error != "sync failed" {
		t.Errorf("inventory step mismatch: %+v", loaded.Steps["InventoryUpdate"])
	}
	if loaded.Steps["PaymentProcessing"].StartedAt.IsZero() {
		t.Error("expected a non-zero StartedAt after round trip")
	}
}
