package miniengine

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Store keeps workflow state as one JSON file per order inside a directory.
// The real engine uses SQLite/Postgres; files keep these examples dependency
// free and easy to inspect.
type Store struct {
	dir string
}

// NewStore creates dir if needed and returns a store writing into it.
func NewStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("creating state directory %s: %w", dir, err)
	}
	return &Store{dir: dir}, nil
}

// Dir is the directory holding the state files.
func (s *Store) Dir() string { return s.dir }

func (s *Store) path(id string) (string, error) {
	if id == "" || strings.ContainsAny(id, `/\`) || strings.Contains(id, "..") {
		return "", fmt.Errorf("invalid order id %q", id)
	}
	return filepath.Join(s.dir, id+".json"), nil
}

// Save writes the order atomically: write a temp file, then rename over the
// target. A crash can therefore never leave a half-written checkpoint.
func (s *Store) Save(order *Order) error {
	target, err := s.path(order.ID)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(order, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding order %s: %w", order.ID, err)
	}

	tmp, err := os.CreateTemp(s.dir, order.ID+".*.tmp")
	if err != nil {
		return fmt.Errorf("creating temp state file for %s: %w", order.ID, err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op once the rename below succeeds

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("writing state for %s: %w", order.ID, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing state file for %s: %w", order.ID, err)
	}
	if err := os.Rename(tmpName, target); err != nil {
		return fmt.Errorf("committing state for %s: %w", order.ID, err)
	}
	return nil
}

// Load reads an order's saved state. A missing order is an error, not a
// silent empty order — "no state" and "blank state" are different things.
func (s *Store) Load(id string) (*Order, error) {
	target, err := s.path(id)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(target)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("no saved state for order %s", id)
	}
	if err != nil {
		return nil, fmt.Errorf("reading state for order %s: %w", id, err)
	}
	var order Order
	if err := json.Unmarshal(data, &order); err != nil {
		return nil, fmt.Errorf("decoding state for order %s: %w", id, err)
	}
	if order.Steps == nil {
		order.Steps = make(map[string]StepState)
	}
	return &order, nil
}

// Exists reports whether any state was ever saved for id.
func (s *Store) Exists(id string) bool {
	target, err := s.path(id)
	if err != nil {
		return false
	}
	_, err = os.Stat(target)
	return err == nil
}
