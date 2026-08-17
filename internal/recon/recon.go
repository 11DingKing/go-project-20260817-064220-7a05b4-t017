// Package recon orchestrates the reconciliation: it takes parsed records,
// resolves the configured prices/loss/work-fee/tax per record, recomputes the
// payable, compares it against the recorded amount, detects exceptions
// (weight mismatch, duplicate orders, price out of bounds, cross-day price
// lock conflicts, missing configuration and parse errors) and assembles a
// report. Progress is committed to a state store in batches so that a run is
// idempotent and resumable.
package recon

import (
	"context"
	"fmt"
	"sort"
	"sync"

	"github.com/goldrecon/goldrecon/internal/calc"
	"github.com/goldrecon/goldrecon/internal/config"
	"github.com/goldrecon/goldrecon/internal/fixed"
	"github.com/goldrecon/goldrecon/internal/model"
	"github.com/goldrecon/goldrecon/internal/record"
	"github.com/goldrecon/goldrecon/internal/state"
)

// Options controls a reconciliation run.
type Options struct {
	// Concurrency is the number of records settled in parallel per batch.
	// Defaults to 1 (sequential).
	Concurrency int
	// ReadOnly avoids committing new entries; uncommitted records are
	// classified only as deferred or pending. Used by the report command.
	ReadOnly bool
	// InputFile and InputHash identify the input for the report.
	InputFile string
	InputHash string
}

// Reconcile settles all processable records and returns a report. If the
// context is canceled, processing stops, the report reflects whatever was
// committed so far (status "interrupted") and the context error is returned.
func Reconcile(
	ctx context.Context,
	recs []record.Record,
	parseErrs []record.ParseError,
	cfg *config.Config,
	st *state.Store,
	opts Options,
) (*model.Report, error) {
	conc := opts.Concurrency
	if conc < 1 {
		conc = 1
	}

	dupSet := detectDuplicates(recs)

	// snapshot of already-committed orders, used to compute "skipped" count.
	initial := st.Snapshot()
	initialCommitted := initial.Entries

	var pending []record.Record
	for _, r := range recs {
		if dupSet[r.OrderNo] {
			continue
		}
		if _, ok := initialCommitted[r.OrderNo]; ok {
			continue
		}
		pending = append(pending, r)
	}

	outcomes := make(map[string]outcome, len(pending))

	for i := 0; i < len(pending); i += conc {
		if err := ctx.Err(); err != nil {
			snap := st.Snapshot()
			rep := buildReport(recs, parseErrs, dupSet, snap.Entries, initialCommitted, outcomes, opts, "interrupted")
			return rep, err
		}
		end := i + conc
		if end > len(pending) {
			end = len(pending)
		}
		chunk := pending[i:end]
		results := make([]outcome, len(chunk))
		var wg sync.WaitGroup
		for j, r := range chunk {
			wg.Add(1)
			go func(r record.Record, j int) {
				defer wg.Done()
				results[j] = processRecord(r, cfg, opts.ReadOnly)
			}(r, j)
		}
		wg.Wait()

		var batch []state.Entry
		for j, r := range chunk {
			o := results[j]
			outcomes[r.OrderNo] = o
			if o.blocker == nil && o.result != nil {
				batch = append(batch, entryFrom(r, o))
			}
		}
		if len(batch) > 0 {
			if err := st.Commit(batch); err != nil {
				return nil, fmt.Errorf("recon: commit: %w", err)
			}
		}
	}

	rep := buildReport(recs, parseErrs, dupSet, st.Snapshot().Entries, initialCommitted, outcomes, opts, "completed")
	return rep, nil
}

// outcome is the result of attempting to settle one record.
type outcome struct {
	blocker *model.Exception
	result  *calc.Result
	excs    []model.Exception
	diff    fixed.Decimal
}

// detectDuplicates returns the set of order numbers that appear more than once.
func detectDuplicates(recs []record.Record) map[string]bool {
	seen := map[string]int{}
	for _, r := range recs {
		seen[r.OrderNo]++
	}
	dup := map[string]bool{}
	for o, n := range seen {
		if n > 1 {
			dup[o] = true
		}
	}
	return dup
}

// classifyBlocker returns a non-nil exception when a record cannot be settled
// because a required configuration value is missing. Such records are not
// committed, so a later run with corrected configuration retries them.
func classifyBlocker(rec record.Record, cfg *config.Config) *model.Exception {
	if _, ok := cfg.LossRateFor(rec.Grade); !ok {
		return &model.Exception{OrderNo: rec.OrderNo, LineNo: rec.LineNo, Code: model.CodeUnknownGrade,
			Message: fmt.Sprintf("no loss rate configured for grade %q", rec.Grade)}
	}
	if _, ok := cfg.WorkFeeFor(rec.Grade); !ok {
		return &model.Exception{OrderNo: rec.OrderNo, LineNo: rec.LineNo, Code: model.CodeUnknownGrade,
			Message: fmt.Sprintf("no work fee configured for grade %q", rec.Grade)}
	}
	date := rec.PriceLockDate
	if date == "" {
		date = rec.Date
	}
	if _, ok := cfg.PriceFor(date, rec.Grade); !ok {
		return &model.Exception{OrderNo: rec.OrderNo, LineNo: rec.LineNo, Code: model.CodeMissingPrice,
			Message: fmt.Sprintf("no price window for date %s grade %q", date, rec.Grade)}
	}
	if _, _, ok := cfg.TaxRateFor(rec.TaxCategory); !ok {
		cat := rec.TaxCategory
		if cat == "" {
			cat = cfg.DefaultTax
		}
		return &model.Exception{OrderNo: rec.OrderNo, LineNo: rec.LineNo, Code: model.CodeUnknownTax,
			Message: fmt.Sprintf("no tax rate configured for category %q", cat)}
	}
	return nil
}

// processRecord settles one record (or classifies it as deferred / pending in
// read-only mode).
func processRecord(rec record.Record, cfg *config.Config, readOnly bool) outcome {
	if b := classifyBlocker(rec, cfg); b != nil {
		return outcome{blocker: b}
	}
	if readOnly {
		return outcome{}
	}
	res, excs := settle(rec, cfg)
	diff := res.NetPayable.Sub(rec.RecordedAmount)
	return outcome{result: &res, excs: excs, diff: diff}
}

// settle computes the result and the non-blocking exceptions for one record.
// It assumes classifyBlocker returned nil.
func settle(rec record.Record, cfg *config.Config) (calc.Result, []model.Exception) {
	date := rec.PriceLockDate
	if date == "" {
		date = rec.Date
	}
	window, _ := cfg.PriceFor(date, rec.Grade)
	loss, _ := cfg.LossRateFor(rec.Grade)
	if rec.LossRateOverride.IsPositive() {
		loss = rec.LossRateOverride
	}
	work, _ := cfg.WorkFeeFor(rec.Grade)
	if rec.WorkFeeOverride.IsPositive() {
		work = rec.WorkFeeOverride
	}
	tax, _, _ := cfg.TaxRateFor(rec.TaxCategory)

	var excs []model.Exception
	if rec.PriceLockDate != "" && rec.PriceLockDate != rec.Date {
		excs = append(excs, model.Exception{
			OrderNo: rec.OrderNo, LineNo: rec.LineNo, Code: model.CodePriceLockConflict,
			Message: fmt.Sprintf("price locked on %s but transaction dated %s", rec.PriceLockDate, rec.Date),
		})
	}
	settledPrice := window.Close
	if rec.UnitPrice.IsPositive() {
		settledPrice = rec.UnitPrice
	}
	if rec.UnitPrice.IsPositive() {
		lo := window.Min.Sub(cfg.PriceTolerance)
		hi := window.Max.Add(cfg.PriceTolerance)
		if rec.UnitPrice.Cmp(lo) < 0 || rec.UnitPrice.Cmp(hi) > 0 {
			excs = append(excs, model.Exception{
				OrderNo: rec.OrderNo, LineNo: rec.LineNo, Code: model.CodePriceOutOfBounds,
				Message: fmt.Sprintf("unit price %s outside window [%s,%s] (date %s)",
					rec.UnitPrice.String(), window.Min.String(), window.Max.String(), date),
			})
		}
	}
	in := calc.Inputs{
		OldWeight:   rec.OldWeight,
		NewWeight:   rec.NewWeight,
		BarWeight:   rec.BarWeight,
		Price:       settledPrice,
		LossRate:    loss,
		WorkFeeRate: work,
		TaxRate:     tax,
	}
	var res calc.Result
	switch rec.Type {
	case record.TypeTradeIn:
		res = calc.ComputeTradeIn(in)
	case record.TypeBar:
		res = calc.ComputeBar(in)
	}
	diff := res.NetPayable.Sub(rec.RecordedAmount)
	if diff.Abs().Cmp(cfg.AmountTolerance) > 0 {
		excs = append(excs, model.Exception{
			OrderNo: rec.OrderNo, LineNo: rec.LineNo, Code: model.CodeWeightMismatch,
			Message: fmt.Sprintf("recomputed %s vs recorded %s, diff %s exceeds tolerance %s",
				res.NetPayable.String(), rec.RecordedAmount.String(), diff.String(), cfg.AmountTolerance.String()),
		})
	}
	return res, excs
}

func entryFrom(rec record.Record, o outcome) state.Entry {
	status := "ok"
	if len(o.excs) > 0 {
		status = "exception"
	}
	return state.Entry{
		OrderNo:        rec.OrderNo,
		LineNo:         rec.LineNo,
		Type:           string(rec.Type),
		Status:         status,
		NetPayable:     o.result.NetPayable,
		RecordedAmount: rec.RecordedAmount,
		Diff:           o.diff,
		Exceptions:     o.excs,
	}
}

// buildReport assembles the report from parse errors, duplicates, the committed
// snapshot and the freshly produced outcomes.
func buildReport(
	recs []record.Record,
	parseErrs []record.ParseError,
	dupSet map[string]bool,
	committed map[string]state.Entry,
	initial map[string]state.Entry,
	outcomes map[string]outcome,
	opts Options,
	status string,
) *model.Report {
	parseByLine := groupParseErrors(parseErrs)
	var results []model.LineResult
	var exceptions []model.Exception
	var tot model.Totals

	for lineNo, pes := range parseByLine {
		lr := model.LineResult{LineNo: lineNo, Status: model.StatusParseError}
		primary := pes[0]
		lr.Exceptions = toParseExceptions(pes)
		exceptions = append(exceptions, toParseExceptions(pes)...)
		results = append(results, lr)
		tot.ParseErrors++
		_ = primary
	}

	for _, rec := range recs {
		if dupSet[rec.OrderNo] {
			exc := model.Exception{
				OrderNo: rec.OrderNo, LineNo: rec.LineNo, Code: model.CodeDuplicateOrder,
				Message: fmt.Sprintf("order %s appears more than once", rec.OrderNo),
			}
			results = append(results, model.LineResult{
				LineNo: rec.LineNo, OrderNo: rec.OrderNo, Type: string(rec.Type),
				Status: model.StatusDuplicate, RecordedAmount: rec.RecordedAmount,
				Exceptions: []model.Exception{exc},
			})
			exceptions = append(exceptions, exc)
			tot.Duplicates++
			continue
		}
		if e, ok := committed[rec.OrderNo]; ok {
			lr := model.LineResult{
				LineNo: rec.LineNo, OrderNo: rec.OrderNo, Type: e.Type,
				Status:     model.LineStatus(e.Status),
				NetPayable: e.NetPayable, RecordedAmount: e.RecordedAmount, Diff: e.Diff,
				Exceptions: e.Exceptions,
			}
			exceptions = append(exceptions, e.Exceptions...)
			results = append(results, lr)
			if _, wasInitial := initial[rec.OrderNo]; wasInitial {
				tot.Skipped++
			}
			if e.Status == "ok" {
				tot.OK++
			} else {
				tot.SettledWithException++
			}
			tot.TotalNetPayable = tot.TotalNetPayable.Add(e.NetPayable)
			tot.TotalRecorded = tot.TotalRecorded.Add(e.RecordedAmount)
			tot.TotalDiff = tot.TotalDiff.Add(e.Diff)
			continue
		}
		o, ok := outcomes[rec.OrderNo]
		if !ok {
			results = append(results, model.LineResult{
				LineNo: rec.LineNo, OrderNo: rec.OrderNo, Type: string(rec.Type),
				Status: model.StatusPending, RecordedAmount: rec.RecordedAmount,
			})
			continue
		}
		if o.blocker != nil {
			results = append(results, model.LineResult{
				LineNo: rec.LineNo, OrderNo: rec.OrderNo, Type: string(rec.Type),
				Status: model.StatusDeferred, RecordedAmount: rec.RecordedAmount,
				Exceptions: []model.Exception{*o.blocker},
			})
			exceptions = append(exceptions, *o.blocker)
			tot.Deferred++
			continue
		}
		if o.result == nil {
			results = append(results, model.LineResult{
				LineNo: rec.LineNo, OrderNo: rec.OrderNo, Type: string(rec.Type),
				Status: model.StatusPending, RecordedAmount: rec.RecordedAmount,
			})
			continue
		}
		st := model.StatusOK
		if len(o.excs) > 0 {
			st = model.StatusException
		}
		lr := model.LineResult{
			LineNo: rec.LineNo, OrderNo: rec.OrderNo, Type: string(rec.Type),
			Status: st, NetPayable: o.result.NetPayable, RecordedAmount: rec.RecordedAmount,
			Diff: o.diff, Exceptions: o.excs,
		}
		exceptions = append(exceptions, o.excs...)
		results = append(results, lr)
		if st == model.StatusOK {
			tot.OK++
		} else {
			tot.SettledWithException++
		}
		tot.TotalNetPayable = tot.TotalNetPayable.Add(o.result.NetPayable)
		tot.TotalRecorded = tot.TotalRecorded.Add(rec.RecordedAmount)
		tot.TotalDiff = tot.TotalDiff.Add(o.diff)
	}

	sort.SliceStable(results, func(i, j int) bool { return results[i].LineNo < results[j].LineNo })

	tot.TotalLines = len(results)
	tot.Exceptions = len(exceptions)

	return &model.Report{
		RunID: opts.InputHash, InputFile: opts.InputFile, InputHash: opts.InputHash,
		Status: status, GeneratedAt: nowUTC(), Totals: tot,
		Results: results, Exceptions: exceptions,
	}
}

func groupParseErrors(pes []record.ParseError) map[int][]record.ParseError {
	m := map[int][]record.ParseError{}
	for _, e := range pes {
		m[e.LineNo] = append(m[e.LineNo], e)
	}
	return m
}

func toParseExceptions(pes []record.ParseError) []model.Exception {
	out := make([]model.Exception, 0, len(pes))
	for _, e := range pes {
		out = append(out, model.Exception{
			LineNo: e.LineNo, Code: model.CodeParseError,
			Message: e.Reason, Detail: fmt.Sprintf("field=%s value=%q", e.Field, e.Value),
		})
	}
	return out
}
