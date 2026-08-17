package recon

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/goldrecon/goldrecon/internal/calc"
	"github.com/goldrecon/goldrecon/internal/config"
	"github.com/goldrecon/goldrecon/internal/fixed"
	"github.com/goldrecon/goldrecon/internal/model"
	"github.com/goldrecon/goldrecon/internal/record"
	"github.com/goldrecon/goldrecon/internal/state"
)

const testConfigJSON = `{
  "prices": {
    "2026-08-16": {
      "AU999":  {"open":"750.00","close":"751.00","min":"748.00","max":"754.00"},
      "AU9999": {"open":"760.00","close":"761.00","min":"758.00","max":"764.00"}
    },
    "2026-08-17": {
      "AU999":  {"open":"750.00","close":"751.00","min":"748.00","max":"754.00"},
      "AU9999": {"open":"760.00","close":"761.00","min":"758.00","max":"764.00"}
    }
  },
  "loss_rates": {"AU999":"0.005","AU9999":"0.003"},
  "work_fee": {"AU999":"12.00","AU9999":"15.00"},
  "tax_rates": {"standard":"0.13","reduced":"0.09","exempt":"0"},
  "default_tax": "standard",
  "price_tolerance": "0.50",
  "amount_tolerance": "0.01"
}`

func loadTestConfig(t *testing.T) *config.Config {
	t.Helper()
	c, err := config.LoadFromReader(strings.NewReader(testConfigJSON))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// tradeIn builds a trade-in record. If recorded is empty it is set to the
// correct payable so the record settles cleanly.
func tradeIn(orderNo string, oldW, newW fixed.Decimal, price, recorded, lockDate, grade string) record.Record {
	r := record.Record{
		OrderNo: orderNo, Date: "2026-08-17", Type: record.TypeTradeIn,
		StoreID: "S1", Channel: record.ChannelStore, Grade: grade,
		OldWeight: oldW, NewWeight: newW, TaxCategory: "standard",
		PriceLockDate: lockDate, LineNo: 0,
	}
	if price != "" {
		r.UnitPrice = fixed.MustParse(price)
	}
	if recorded == "" {
		p := r.UnitPrice
		if !p.IsPositive() {
			p = fixed.MustParse("751.00")
		}
		res := calc.ComputeTradeIn(calc.Inputs{
			OldWeight: oldW, NewWeight: newW, Price: p,
			LossRate: fixed.MustParse("0.005"), WorkFeeRate: fixed.MustParse("12.00"),
			TaxRate: fixed.MustParse("0.13"),
		})
		r.RecordedAmount = res.NetPayable
	} else {
		r.RecordedAmount = fixed.MustParse(recorded)
	}
	return r
}

func bar(orderNo string, barW fixed.Decimal, price, recorded string) record.Record {
	r := record.Record{
		OrderNo: orderNo, Date: "2026-08-17", Type: record.TypeBar,
		StoreID: "S1", Channel: record.ChannelBank, Grade: "AU9999",
		BarWeight: barW, TaxCategory: "standard", LineNo: 0,
	}
	if price != "" {
		r.UnitPrice = fixed.MustParse(price)
	}
	if recorded == "" {
		p := r.UnitPrice
		if !p.IsPositive() {
			p = fixed.MustParse("761.00")
		}
		res := calc.ComputeBar(calc.Inputs{
			BarWeight: barW, Price: p, WorkFeeRate: fixed.MustParse("15.00"),
			TaxRate: fixed.MustParse("0.13"),
		})
		r.RecordedAmount = res.NetPayable
	} else {
		r.RecordedAmount = fixed.MustParse(recorded)
	}
	return r
}

func withLines(recs []record.Record, start int) []record.Record {
	for i := range recs {
		recs[i].LineNo = start + i
	}
	return recs
}

func TestReconcileHappyPath(t *testing.T) {
	cfg := loadTestConfig(t)
	dir := t.TempDir()
	st, _ := state.Load(filepath.Join(dir, "state.json"))
	recs := withLines([]record.Record{
		tradeIn("T1", fixed.MustParse("10"), fixed.MustParse("12"), "", "", "", "AU999"),
		bar("B1", fixed.MustParse("20"), "", ""),
	}, 2)
	rep, err := Reconcile(context.Background(), recs, nil, cfg, st, Options{Concurrency: 2})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Status != "completed" {
		t.Errorf("status = %s", rep.Status)
	}
	if rep.Totals.OK != 2 || rep.Totals.SettledWithException != 0 {
		t.Errorf("totals = %+v", rep.Totals)
	}
	if ExitCodeFor(rep) != ExitOK {
		t.Errorf("exit = %d", ExitCodeFor(rep))
	}
	if st.EntryCount() != 2 {
		t.Errorf("committed = %d", st.EntryCount())
	}
}

func TestReconcileExceptions(t *testing.T) {
	cfg := loadTestConfig(t)
	dir := t.TempDir()
	st, _ := state.Load(filepath.Join(dir, "state.json"))
	// duplicate
	dup1 := tradeIn("DUP", fixed.MustParse("10"), fixed.MustParse("12"), "", "", "", "AU999")
	dup2 := dup1
	dup2.LineNo = 0
	recs := withLines([]record.Record{
		tradeIn("W1", fixed.MustParse("10"), fixed.MustParse("12"), "", "100.00", "", "AU999"),     // weight mismatch
		tradeIn("P1", fixed.MustParse("10"), fixed.MustParse("12"), "999.00", "", "", "AU999"),     // price out of bounds
		tradeIn("L1", fixed.MustParse("10"), fixed.MustParse("12"), "", "", "2026-08-15", "AU999"), // lock date unconfigured => MISSING_PRICE (deferred)
		dup1, dup2, // duplicate
		tradeIn("LC1", fixed.MustParse("10"), fixed.MustParse("12"), "", "", "2026-08-16", "AU999"), // cross-day lock, both dates configured
	}, 2)
	// force unknown grade + unknown tax records
	recs = append(recs,
		record.Record{OrderNo: "U1", Date: "2026-08-17", Type: record.TypeBar, Grade: "AU333",
			BarWeight: fixed.MustParse("5"), TaxCategory: "standard", RecordedAmount: fixed.MustParse("100"), LineNo: 8},
		record.Record{OrderNo: "X1", Date: "2026-08-17", Type: record.TypeBar, Grade: "AU9999",
			BarWeight: fixed.MustParse("5"), TaxCategory: "nonexistent", RecordedAmount: fixed.MustParse("100"), LineNo: 9},
	)
	// parse errors
	perrs := []record.ParseError{{LineNo: 99, Field: "recorded_amount", Value: "abc", Reason: "bad number"}}

	rep, err := Reconcile(context.Background(), recs, perrs, cfg, st, Options{Concurrency: 3})
	if err != nil {
		t.Fatal(err)
	}
	codes := map[model.ExceptionCode]int{}
	for _, e := range rep.Exceptions {
		codes[e.Code]++
	}
	wantCodes := []model.ExceptionCode{
		model.CodeWeightMismatch, model.CodePriceOutOfBounds,
		model.CodePriceLockConflict, model.CodeDuplicateOrder,
		model.CodeUnknownGrade, model.CodeUnknownTax, model.CodeParseError,
	}
	for _, c := range wantCodes {
		if codes[c] == 0 {
			t.Errorf("missing expected exception %s (have %+v)", c, codes)
		}
	}
	// L1 locks on 2026-08-15 which is not configured => MISSING_PRICE (blocker, deferred).
	if codes[model.CodeMissingPrice] == 0 {
		t.Errorf("missing MISSING_PRICE exception (have %+v)", codes)
	}
	if ExitCodeFor(rep) != ExitExceptions {
		t.Errorf("exit = %d, want exceptions", ExitCodeFor(rep))
	}
}

func TestReconcileIdempotent(t *testing.T) {
	cfg := loadTestConfig(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	st, _ := state.Load(path)
	recs := withLines([]record.Record{
		tradeIn("I1", fixed.MustParse("10"), fixed.MustParse("12"), "", "", "", "AU999"),
		bar("I2", fixed.MustParse("20"), "", ""),
	}, 2)
	rep1, err := Reconcile(context.Background(), recs, nil, cfg, st, Options{Concurrency: 2})
	if err != nil {
		t.Fatal(err)
	}
	st2, _ := state.Load(path)
	rep2, err := Reconcile(context.Background(), recs, nil, cfg, st2, Options{Concurrency: 2})
	if err != nil {
		t.Fatal(err)
	}
	if rep2.Totals.Skipped != 2 {
		t.Errorf("second run skipped = %d, want 2", rep2.Totals.Skipped)
	}
	if rep2.Totals.OK != 2 {
		t.Errorf("second run ok = %d", rep2.Totals.OK)
	}
	if rep2.Totals.TotalNetPayable.Cmp(rep1.Totals.TotalNetPayable) != 0 {
		t.Errorf("double-counted: %s vs %s", rep2.Totals.TotalNetPayable, rep1.Totals.TotalNetPayable)
	}
	if st2.EntryCount() != 2 {
		t.Errorf("entry count grew to %d", st2.EntryCount())
	}
}

func TestReconcileResumeAfterInterrupt(t *testing.T) {
	cfg := loadTestConfig(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	st, _ := state.Load(path)
	// Simulate a prior interrupted run that committed T1 only.
	prior := tradeIn("R1", fixed.MustParse("10"), fixed.MustParse("12"), "", "", "", "AU999")
	prior.LineNo = 2
	if err := st.Commit([]state.Entry{{
		OrderNo: "R1", LineNo: 2, Type: "tradein", Status: "ok",
		NetPayable: prior.RecordedAmount, RecordedAmount: prior.RecordedAmount,
	}}); err != nil {
		t.Fatal(err)
	}
	recs := withLines([]record.Record{
		prior,
		tradeIn("R2", fixed.MustParse("8"), fixed.MustParse("10"), "", "", "", "AU999"),
		bar("R3", fixed.MustParse("20"), "", ""),
	}, 2)

	// Canceled context: nothing new should be processed.
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	rep, err := Reconcile(canceled, recs, nil, cfg, st, Options{Concurrency: 1})
	if err == nil {
		t.Fatal("expected canceled error")
	}
	if rep == nil || rep.Status != "interrupted" {
		t.Fatalf("expected interrupted report, got %+v", rep)
	}

	// Resume with a fresh context: R1 skipped, R2/R3 settled.
	st2, _ := state.Load(path)
	rep2, err := Reconcile(context.Background(), recs, nil, cfg, st2, Options{Concurrency: 1})
	if err != nil {
		t.Fatal(err)
	}
	if rep2.Totals.Skipped != 1 {
		t.Errorf("skipped = %d, want 1", rep2.Totals.Skipped)
	}
	if rep2.Totals.OK != 3 {
		t.Errorf("ok = %d, want 3 (R1 resumed + R2/R3 settled)", rep2.Totals.OK)
	}
	if st2.EntryCount() != 3 {
		t.Errorf("committed = %d, want 3", st2.EntryCount())
	}
}

func TestReconcileConcurrencyMatchesSequential(t *testing.T) {
	cfg := loadTestConfig(t)
	var recs []record.Record
	for i := 0; i < 20; i++ {
		if i%2 == 0 {
			recs = append(recs, tradeIn("C"+itoa(i), fixed.MustParse("10"), fixed.MustParse("12"), "", "", "", "AU999"))
		} else {
			recs = append(recs, bar("C"+itoa(i), fixed.MustParse("20"), "", ""))
		}
	}
	recs = withLines(recs, 2)

	dir1 := t.TempDir()
	st1, _ := state.Load(filepath.Join(dir1, "state.json"))
	rep1, err := Reconcile(context.Background(), recs, nil, cfg, st1, Options{Concurrency: 1})
	if err != nil {
		t.Fatal(err)
	}

	dir2 := t.TempDir()
	st2, _ := state.Load(filepath.Join(dir2, "state.json"))
	rep2, err := Reconcile(context.Background(), recs, nil, cfg, st2, Options{Concurrency: 8})
	if err != nil {
		t.Fatal(err)
	}

	if rep2.Totals.OK != rep1.Totals.OK {
		t.Errorf("ok %d vs %d", rep2.Totals.OK, rep1.Totals.OK)
	}
	if rep2.Totals.TotalNetPayable.Cmp(rep1.Totals.TotalNetPayable) != 0 {
		t.Errorf("net %s vs %s", rep2.Totals.TotalNetPayable, rep1.Totals.TotalNetPayable)
	}
	// ordered by line number both times
	for i := range rep1.Results {
		if rep1.Results[i].OrderNo != rep2.Results[i].OrderNo {
			t.Errorf("result order differs at %d: %s vs %s", i, rep1.Results[i].OrderNo, rep2.Results[i].OrderNo)
		}
	}
}

func TestReconcileReadOnlyReport(t *testing.T) {
	cfg := loadTestConfig(t)
	dir := t.TempDir()
	st, _ := state.Load(filepath.Join(dir, "state.json"))
	recs := withLines([]record.Record{
		tradeIn("RO1", fixed.MustParse("10"), fixed.MustParse("12"), "", "", "", "AU999"),
		record.Record{OrderNo: "RO2", Date: "2026-08-17", Type: record.TypeBar, Grade: "AU333",
			BarWeight: fixed.MustParse("5"), TaxCategory: "standard", RecordedAmount: fixed.MustParse("100")},
	}, 2)
	rep, err := Reconcile(context.Background(), recs, nil, cfg, st, Options{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	// read-only must not commit anything
	if st.EntryCount() != 0 {
		t.Errorf("read-only committed %d", st.EntryCount())
	}
	// RO1 pending, RO2 deferred (unknown grade)
	statuses := map[string]model.LineStatus{}
	for _, r := range rep.Results {
		statuses[r.OrderNo] = r.Status
	}
	if statuses["RO1"] != model.StatusPending {
		t.Errorf("RO1 = %s", statuses["RO1"])
	}
	if statuses["RO2"] != model.StatusDeferred {
		t.Errorf("RO2 = %s", statuses["RO2"])
	}
}

// itoa avoids strconv in a hot test path name helper.
func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b []byte
	for i > 0 {
		b = append([]byte{byte('0' + i%10)}, b...)
		i /= 10
	}
	return string(b)
}

// ensure sync is used (guards future state usage in tests).
var _ = sync.Mutex{}
