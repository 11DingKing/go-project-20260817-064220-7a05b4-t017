package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const cleanLedger = "order_no\tdate\ttype\tstore_id\tchannel\tgrade\told_weight\tnew_weight\tbar_weight\tunit_price\twork_fee_rate\tloss_rate\ttax_category\trecorded_amount\tprice_lock_date\n" +
	"TR-1\t2026-08-17\ttradein\tS1\tstore\tAU999\t10.0000\t12.0000\t0\t\t\t\tstandard\t1902.4115\t\n" +
	"BR-1\t2026-08-17\tbar\tS2\tbank\tAU9999\t0\t0\t20.0000\t761.00\t15.00\t0.003\tstandard\t17537.60\t2026-08-17\n"

const sampleConfig = `{
  "prices": {"2026-08-17": {
    "AU999":  {"open":"750.00","close":"751.00","min":"748.00","max":"754.00"},
    "AU9999": {"open":"760.00","close":"761.00","min":"758.00","max":"764.00"}
  }},
  "loss_rates": {"AU999":"0.005","AU9999":"0.003"},
  "work_fee":   {"AU999":"12.00","AU9999":"15.00"},
  "tax_rates":  {"standard":"0.13","reduced":"0.09","exempt":"0"},
  "default_tax":"standard",
  "price_tolerance":"0.50",
  "amount_tolerance":"0.01"
}`

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCLIConfigCheck(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"config.json": sampleConfig})
	if code := run([]string{"config-check", "-c", filepath.Join(dir, "config.json")}); code != exitOK {
		t.Errorf("valid config exit = %d, want 0", code)
	}
	if code := run([]string{"config-check", "-c", filepath.Join(dir, "missing.json")}); code != exitF {
		t.Errorf("missing config exit = %d, want 2", code)
	}
}

func TestCLIRunCleanAndIdempotent(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"config.json": sampleConfig,
		"ledger.tsv":  cleanLedger,
	})
	cfg := filepath.Join(dir, "config.json")
	ledger := filepath.Join(dir, "ledger.tsv")
	st := filepath.Join(dir, "state.json")
	out := filepath.Join(dir, "out")

	if code := run([]string{"run", "-i", ledger, "-c", cfg, "-s", st, "-o", out}); code != exitOK {
		t.Fatalf("first run exit = %d, want 0", code)
	}
	for _, f := range []string{"reconciliation.json", "exceptions.json", "summary.txt"} {
		if _, err := os.Stat(filepath.Join(out, f)); err != nil {
			t.Errorf("missing output %s: %v", f, err)
		}
	}
	data, err := os.ReadFile(filepath.Join(out, "reconciliation.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte(`"status": "ok"`)) {
		t.Errorf("expected an ok line in report: %s", data)
	}

	// second run: idempotent -> still exit 0, orders skipped
	if code := run([]string{"run", "-i", ledger, "-c", cfg, "-s", st, "-o", out}); code != exitOK {
		t.Fatalf("second run exit = %d, want 0", code)
	}
	sum, _ := os.ReadFile(filepath.Join(out, "summary.txt"))
	if !bytes.Contains(sum, []byte("skipped (resumed):  2")) {
		t.Errorf("expected 2 skipped on re-run: %s", sum)
	}
}

func TestCLIRunWithExceptions(t *testing.T) {
	dir := t.TempDir()
	// ledger with a duplicate order and a deliberately wrong recorded amount
	ledger := cleanLedger +
		"TR-1\t2026-08-17\ttradein\tS1\tstore\tAU999\t10.0000\t12.0000\t0\t\t\t\tstandard\t100.00\t\n"
	writeFiles(t, dir, map[string]string{"config.json": sampleConfig, "ledger.tsv": ledger})
	cfg := filepath.Join(dir, "config.json")
	st := filepath.Join(dir, "state.json")
	out := filepath.Join(dir, "out")
	code := run([]string{"run", "-i", filepath.Join(dir, "ledger.tsv"), "-c", cfg, "-s", st, "-o", out})
	if code != exitEx {
		t.Fatalf("exit = %d, want 1 (exceptions)", code)
	}
	data, _ := os.ReadFile(filepath.Join(out, "exceptions.json"))
	var wrap struct {
		Count int `json:"count"`
	}
	if err := json.Unmarshal(data, &wrap); err != nil {
		t.Fatal(err)
	}
	if wrap.Count == 0 {
		t.Errorf("expected exceptions, got count=%d", wrap.Count)
	}
}

func TestCLIMissingConfigFlag(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"ledger.tsv": cleanLedger})
	if code := run([]string{"run", "-i", filepath.Join(dir, "ledger.tsv")}); code != exitF {
		t.Errorf("exit = %d, want 2", code)
	}
}

func TestCLIReportReadOnly(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"config.json": sampleConfig, "ledger.tsv": cleanLedger})
	cfg := filepath.Join(dir, "config.json")
	ledger := filepath.Join(dir, "ledger.tsv")
	st := filepath.Join(dir, "state.json")
	out := filepath.Join(dir, "out")

	// run once to populate state
	run([]string{"run", "-i", ledger, "-c", cfg, "-s", st, "-o", out})
	info, _ := os.Stat(st)
	sizeBefore := info.Size()

	// report must not mutate state
	code := run([]string{"report", "-i", ledger, "-c", cfg, "-s", st, "-o", out})
	if code != exitOK {
		t.Errorf("report exit = %d, want 0", code)
	}
	info2, _ := os.Stat(st)
	if info2.Size() != sizeBefore {
		t.Errorf("report mutated state: %d -> %d", sizeBefore, info2.Size())
	}
	sum, _ := os.ReadFile(filepath.Join(out, "summary.txt"))
	if !strings.Contains(string(sum), "skipped (resumed):  2") {
		t.Errorf("report should show 2 skipped: %s", sum)
	}
}
