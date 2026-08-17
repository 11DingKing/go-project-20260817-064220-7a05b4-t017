package state

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/goldrecon/goldrecon/internal/fixed"
	"github.com/goldrecon/goldrecon/internal/model"
)

func TestStoreCommitAndLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.IsCommitted("X1") {
		t.Fatal("X1 should not be committed")
	}
	entries := []Entry{
		{OrderNo: "X1", LineNo: 2, Status: "ok", NetPayable: fixed.MustParse("100.00"), RecordedAmount: fixed.MustParse("100.00")},
		{OrderNo: "X2", LineNo: 3, Status: "exception", NetPayable: fixed.MustParse("200.00"),
			Exceptions: []model.Exception{{Code: model.CodeWeightMismatch, Message: "diff"}}},
	}
	if err := s.Commit(entries); err != nil {
		t.Fatal(err)
	}
	if !s.IsCommitted("X1") || !s.IsCommitted("X2") {
		t.Fatal("entries not committed")
	}
	e, ok := s.Get("X2")
	if !ok || len(e.Exceptions) != 1 || e.Exceptions[0].Code != model.CodeWeightMismatch {
		t.Errorf("Get X2 = %+v ok=%v", e, ok)
	}
	s2, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if s2.EntryCount() != 2 {
		t.Errorf("after reload count=%d", s2.EntryCount())
	}
	if !s2.IsCommitted("X1") {
		t.Error("X1 lost after reload")
	}
	if s2.Snapshot().Entries["X1"].ProcessedAt.IsZero() {
		t.Error("ProcessedAt not set")
	}
	if e2, _ := s2.Get("X2"); len(e2.Exceptions) != 1 {
		t.Error("exceptions lost after reload")
	}
}

func TestStoreResetAndStatus(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	s, _ := Load(path)
	_ = s.Commit([]Entry{{OrderNo: "A", Status: "ok"}})
	_ = s.SetRun("run-1", "in.tsv", "deadbeef")
	_ = s.SetStatus(StatusInterrupted)
	if s.Snapshot().Status != StatusInterrupted {
		t.Errorf("status = %s", s.Snapshot().Status)
	}
	if err := s.Reset(); err != nil {
		t.Fatal(err)
	}
	if s.EntryCount() != 0 {
		t.Errorf("count after reset = %d", s.EntryCount())
	}
	s2, _ := Load(path)
	if s2.EntryCount() != 0 {
		t.Errorf("reloaded count = %d", s2.EntryCount())
	}
}

func TestStoreConcurrentCommits(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	s, _ := Load(path)
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_ = s.Commit([]Entry{{
				OrderNo:     orderName(i),
				LineNo:      i,
				Status:      "ok",
				NetPayable:  fixed.FromInt(int64(i)),
				ProcessedAt: time.Now().UTC(),
			}})
		}(i)
	}
	wg.Wait()
	if s.EntryCount() != 50 {
		t.Errorf("count = %d, want 50", s.EntryCount())
	}
	for i := 0; i < 50; i++ {
		if !s.IsCommitted(orderName(i)) {
			t.Errorf("missing %s", orderName(i))
		}
	}
}

func orderName(i int) string {
	return "N" + string(rune('A'+i%26)) + string(rune('A'+i/26))
}
