package record

import (
	"strings"
	"testing"
)

const headerLine = "order_no\tdate\ttype\tstore_id\tchannel\tgrade\told_weight\tnew_weight\tbar_weight\tunit_price\twork_fee_rate\tloss_rate\ttax_category\trecorded_amount\tprice_lock_date"

func sampleLine(cols ...string) string {
	return strings.Join(cols, "\t")
}

func TestParseValidRecords(t *testing.T) {
	in := headerLine + "\n" +
		sampleLine("T001", "2026-08-17", "tradein", "S01", "store", "AU999", "10.0000", "12.0000", "0", "751.00", "12.00", "0.005", "standard", "1500.00", "") + "\n" +
		sampleLine("B001", "2026-08-17", "bar", "S01", "bank", "AU9999", "0", "0", "20.0000", "", "", "", "standard", "15300.00", "2026-08-17") + "\n"
	recs, perrs, err := Parse(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if len(perrs) != 0 {
		t.Fatalf("unexpected parse errors: %+v", perrs)
	}
	if len(recs) != 2 {
		t.Fatalf("got %d records, want 2", len(recs))
	}
	if recs[0].Type != TypeTradeIn || recs[0].OldWeight.String() != "10.00" {
		t.Errorf("rec0 = %+v", recs[0])
	}
	if recs[1].Type != TypeBar || recs[1].PriceLockDate != "2026-08-17" {
		t.Errorf("rec1 = %+v", recs[1])
	}
	if recs[0].LineNo != 2 || recs[1].LineNo != 3 {
		t.Errorf("line numbers wrong: %d %d", recs[0].LineNo, recs[1].LineNo)
	}
}

func TestParseErrorsReportedNotDropped(t *testing.T) {
	in := headerLine + "\n" +
		sampleLine("T001", "2026-08-17", "tradein", "S01", "store", "AU999", "0", "12", "", "", "", "", "standard", "100", "") + "\n" + // old_weight 0
		sampleLine("T002", "bad-date", "tradein", "S01", "store", "AU999", "10", "12", "", "", "", "", "standard", "100", "") + "\n" + // bad date
		sampleLine("B003", "2026-08-17", "widgets", "S01", "store", "AU999", "0", "0", "5", "", "", "", "standard", "100", "") + "\n" + // bad type
		sampleLine("B004", "2026-08-17", "bar", "S01", "store", "AU999", "0", "0", "5", "", "", "", "standard", "not-a-number", "") + "\n" // bad amount
	recs, perrs, err := Parse(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 0 {
		t.Errorf("expected 0 valid records, got %d", len(recs))
	}
	if len(perrs) != 4 {
		t.Errorf("expected 4 parse errors, got %d: %+v", len(perrs), perrs)
	}
	fields := map[string]bool{}
	for _, e := range perrs {
		fields[e.Field] = true
	}
	for _, want := range []string{"old_weight", "date", "type", "recorded_amount"} {
		if !fields[want] {
			t.Errorf("missing parse error for field %q", want)
		}
	}
}

func TestParseHeaderValidation(t *testing.T) {
	// missing required column
	in := "order_no\tdate\ttype\tgrade\n"
	_, _, err := Parse(strings.NewReader(in))
	if err == nil {
		t.Fatal("expected header error")
	}
}

func TestParseColumns(t *testing.T) {
	cols := Columns()
	if len(cols) < 14 {
		t.Errorf("Columns() = %v", cols)
	}
	// ensure required columns are present
	have := map[string]bool{}
	for _, c := range cols {
		have[c] = true
	}
	for _, r := range []string{"order_no", "date", "type", "grade", "tax_category", "recorded_amount"} {
		if !have[r] {
			t.Errorf("Columns missing %q", r)
		}
	}
}
