// Package state persists the reconciliation progress so that a run can be
// resumed after an interruption and re-executed without double-counting
// already-settled orders.
//
// The store is keyed by order number: any order that has been settled (whether
// it ended "ok" or with a data-quality exception such as a weight mismatch) is
// recorded as a committed entry. Orders that cannot be settled because of
// missing configuration are intentionally NOT committed, so a later run with
// corrected configuration retries them.
//
// Saves are atomic (write to a temp file then rename) and in-process mutations
// are guarded by a mutex, so concurrent workers may commit safely.
package state

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/goldrecon/goldrecon/internal/fixed"
	"github.com/goldrecon/goldrecon/internal/model"
)

// Status is the run status persisted in the state file.
type Status string

const (
	StatusRunning     Status = "running"
	StatusCompleted   Status = "completed"
	StatusInterrupted Status = "interrupted"
)

// Entry records the outcome of one settled order.
type Entry struct {
	OrderNo        string            `json:"order_no"`
	LineNo         int               `json:"line_no"`
	Type           string            `json:"type"`
	Status         string            `json:"status"`
	NetPayable     fixed.Decimal     `json:"net_payable"`
	RecordedAmount fixed.Decimal     `json:"recorded_amount"`
	Diff           fixed.Decimal     `json:"diff"`
	Exceptions     []model.Exception `json:"exceptions,omitempty"`
	ProcessedAt    time.Time         `json:"processed_at"`
}

// State is the on-disk progress record.
type State struct {
	RunID     string           `json:"run_id"`
	InputFile string           `json:"input_file"`
	InputHash string           `json:"input_hash"`
	Status    Status           `json:"status"`
	Entries   map[string]Entry `json:"entries"`
	UpdatedAt time.Time        `json:"updated_at"`
}

// Store loads, mutates and persists the state file.
type Store struct {
	path  string
	mu    sync.Mutex
	state State
}

// New creates an empty store bound to path.
func New(path string) *Store {
	return &Store{path: path, state: State{Entries: map[string]Entry{}}}
}

// Load reads an existing state file, or returns an empty store if none exists.
func Load(path string) (*Store, error) {
	s := New(path)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return nil, fmt.Errorf("state: read %s: %w", path, err)
	}
	if len(data) == 0 {
		return s, nil
	}
	if err := json.Unmarshal(data, &s.state); err != nil {
		return nil, fmt.Errorf("state: decode %s: %w", path, err)
	}
	if s.state.Entries == nil {
		s.state.Entries = map[string]Entry{}
	}
	return s, nil
}

// Snapshot returns a deep copy of the current state.
func (s *Store) Snapshot() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cloneLocked()
}

func (s *Store) cloneLocked() State {
	out := s.state
	out.Entries = make(map[string]Entry, len(s.state.Entries))
	for k, v := range s.state.Entries {
		if v.Exceptions != nil {
			ex := make([]model.Exception, len(v.Exceptions))
			copy(ex, v.Exceptions)
			v.Exceptions = ex
		}
		out.Entries[k] = v
	}
	return out
}

// IsCommitted reports whether orderNo was already settled.
func (s *Store) IsCommitted(orderNo string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.state.Entries[orderNo]
	return ok
}

// Get returns a committed entry, if any.
func (s *Store) Get(orderNo string) (Entry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.state.Entries[orderNo]
	return e, ok
}

// Commit merges entries into the store and persists atomically. Entries are
// committed as a batch so that an interrupted batch leaves the prior state
// intact.
func (s *Store) Commit(entries []Entry) error {
	s.mu.Lock()
	for _, e := range entries {
		if e.ProcessedAt.IsZero() {
			e.ProcessedAt = time.Now().UTC()
		}
		s.state.Entries[e.OrderNo] = e
	}
	s.state.UpdatedAt = time.Now().UTC()
	s.mu.Unlock()
	return s.save()
}

// SetRun records run metadata.
func (s *Store) SetRun(runID, inputFile, inputHash string) error {
	s.mu.Lock()
	s.state.RunID = runID
	s.state.InputFile = inputFile
	s.state.InputHash = inputHash
	s.state.Status = StatusRunning
	s.state.UpdatedAt = time.Now().UTC()
	s.mu.Unlock()
	return s.save()
}

// SetStatus persists a run status.
func (s *Store) SetStatus(st Status) error {
	s.mu.Lock()
	s.state.Status = st
	s.state.UpdatedAt = time.Now().UTC()
	s.mu.Unlock()
	return s.save()
}

// Reset deletes the state file and clears in-memory state.
func (s *Store) Reset() error {
	s.mu.Lock()
	s.state = State{Entries: map[string]Entry{}}
	p := s.path
	s.mu.Unlock()
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("state: remove %s: %w", p, err)
	}
	return nil
}

// EntryCount returns the number of committed entries.
func (s *Store) EntryCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.state.Entries)
}

func (s *Store) save() error {
	s.mu.Lock()
	data, err := json.MarshalIndent(s.state, "", "  ")
	s.mu.Unlock()
	if err != nil {
		return fmt.Errorf("state: marshal: %w", err)
	}
	dir := filepath.Dir(s.path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("state: mkdir %s: %w", dir, err)
		}
	}
	tmp, err := os.CreateTemp(dir, ".state-*.tmp")
	if err != nil {
		return fmt.Errorf("state: temp: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("state: write: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("state: close: %w", err)
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		return fmt.Errorf("state: rename: %w", err)
	}
	return nil
}
