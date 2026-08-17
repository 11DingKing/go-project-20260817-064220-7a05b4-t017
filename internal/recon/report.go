package recon

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/goldrecon/goldrecon/internal/model"
)

func nowUTC() time.Time { return time.Now().UTC() }

// WriteReport writes the reconciliation statement (reconciliation.json), the
// exception list (exceptions.json) and a human-readable summary (summary.txt)
// into dir. It returns the first error encountered.
func WriteReport(dir string, rep *model.Report) error {
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("recon: mkdir %s: %w", dir, err)
		}
	}
	if err := writeJSON(filepath.Join(dir, "reconciliation.json"), rep); err != nil {
		return err
	}
	excOnly := struct {
		Count      int               `json:"count"`
		Exceptions []model.Exception `json:"exceptions"`
	}{Count: len(rep.Exceptions), Exceptions: rep.Exceptions}
	if err := writeJSON(filepath.Join(dir, "exceptions.json"), excOnly); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "summary.txt"), []byte(SummaryText(rep)), 0o644); err != nil {
		return fmt.Errorf("recon: write summary: %w", err)
	}
	return nil
}

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("recon: marshal %s: %w", filepath.Base(path), err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("recon: write %s: %w", path, err)
	}
	return nil
}

// SummaryText returns a compact human-readable summary of the report.
func SummaryText(rep *model.Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Gold Reconciliation Report\n")
	fmt.Fprintf(&b, "Run: %s\n", rep.RunID)
	fmt.Fprintf(&b, "Input: %s (sha256: %s)\n", rep.InputFile, rep.InputHash)
	fmt.Fprintf(&b, "Status: %s\n", rep.Status)
	fmt.Fprintf(&b, "Generated: %s\n", rep.GeneratedAt.Format(time.RFC3339))
	fmt.Fprintf(&b, "\nTotals\n")
	t := rep.Totals
	fmt.Fprintf(&b, "  total lines:        %d\n", t.TotalLines)
	fmt.Fprintf(&b, "  ok:                 %d\n", t.OK)
	fmt.Fprintf(&b, "  settled w/ except:  %d\n", t.SettledWithException)
	fmt.Fprintf(&b, "  deferred:           %d\n", t.Deferred)
	fmt.Fprintf(&b, "  duplicates:         %d\n", t.Duplicates)
	fmt.Fprintf(&b, "  parse errors:       %d\n", t.ParseErrors)
	fmt.Fprintf(&b, "  skipped (resumed):  %d\n", t.Skipped)
	fmt.Fprintf(&b, "  exceptions:         %d\n", t.Exceptions)
	fmt.Fprintf(&b, "  total net payable:  %s\n", t.TotalNetPayable.String())
	fmt.Fprintf(&b, "  total recorded:     %s\n", t.TotalRecorded.String())
	fmt.Fprintf(&b, "  total diff:         %s\n", t.TotalDiff.String())
	if len(rep.Exceptions) > 0 {
		fmt.Fprintf(&b, "\nExceptions\n")
		for _, e := range rep.Exceptions {
			fmt.Fprintf(&b, "  line %d [%s] %s: %s\n", e.LineNo, e.Code, e.OrderNo, e.Message)
		}
	}
	return b.String()
}

// ExitCode maps a report to one of the three process exit codes:
//   - 0: processed, no exceptions
//   - 1: processed but at least one exception (data quality or deferred)
//   - 2: not processed (fatal)
type ExitCode int

const (
	ExitOK         ExitCode = 0
	ExitExceptions ExitCode = 1
	ExitFatal      ExitCode = 2
)

// ExitCodeFor returns the exit code implied by a completed report.
func ExitCodeFor(rep *model.Report) ExitCode {
	if rep == nil {
		return ExitFatal
	}
	if rep.HasExceptions() {
		return ExitExceptions
	}
	return ExitOK
}
