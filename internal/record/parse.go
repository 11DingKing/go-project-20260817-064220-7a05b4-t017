package record

import (
	"bufio"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/goldrecon/goldrecon/internal/fixed"
)

// canonical column headers. The first non-empty line of the input must contain
// a tab-separated header; columns may appear in any order and extra columns are
// ignored, but every required column must be present.
var requiredColumns = []string{
	"order_no", "date", "type", "grade", "tax_category", "recorded_amount",
}

// optionalColumns are parsed when present and otherwise left as zero.
var optionalColumns = []string{
	"store_id", "channel", "old_weight", "new_weight", "bar_weight",
	"unit_price", "work_fee_rate", "loss_rate", "price_lock_date",
}

// Parse reads a tab-separated ledger from r and returns the parsed records
// alongside any per-line parse errors. A parse error never aborts the whole
// parse: the offending line is reported and the parser continues.
func Parse(r io.Reader) ([]Record, []ParseError, error) {
	br := bufio.NewReader(r)
	lineNo := 0
	var header map[string]int
	var records []Record
	var errs []ParseError

	first := true
	for {
		raw, isPrefix, err := br.ReadLine()
		if err == io.EOF {
			break
		}
		if err != nil {
			return records, errs, fmt.Errorf("record: read: %w", err)
		}
		lineNo++
		// reassemble overlong lines
		for isPrefix {
			var more []byte
			more, isPrefix, err = br.ReadLine()
			if err != nil {
				return records, errs, fmt.Errorf("record: read: %w", err)
			}
			raw = append(raw, more...)
		}
		line := string(raw)
		if strings.TrimSpace(line) == "" {
			continue
		}
		if first {
			first = false
			h, herr := parseHeader(line)
			if herr != nil {
				return records, errs, herr
			}
			header = h
			continue
		}
		rec, perrs := parseLine(line, lineNo, header)
		errs = append(errs, perrs...)
		if len(perrs) == 0 {
			records = append(records, rec)
		}
	}
	return records, errs, nil
}

func parseHeader(line string) (map[string]int, error) {
	cols := strings.Split(line, "\t")
	header := make(map[string]int, len(cols))
	for i, c := range cols {
		header[strings.TrimSpace(c)] = i
	}
	for _, req := range requiredColumns {
		if _, ok := header[req]; !ok {
			return nil, fmt.Errorf("record: header missing required column %q", req)
		}
	}
	return header, nil
}

func parseLine(line string, lineNo int, header map[string]int) (Record, []ParseError) {
	cols := strings.Split(line, "\t")
	get := func(name string) string {
		i, ok := header[name]
		if !ok || i >= len(cols) {
			return ""
		}
		return strings.TrimSpace(cols[i])
	}
	var perrs []ParseError
	bad := func(field, val, reason string) {
		perrs = append(perrs, ParseError{LineNo: lineNo, Field: field, Value: val, Reason: reason})
	}

	rec := Record{LineNo: lineNo}

	// required string fields
	rec.OrderNo = get("order_no")
	if rec.OrderNo == "" {
		bad("order_no", "", "missing order_no")
	}
	rec.Date = get("date")
	if err := checkDate(rec.Date); err != nil {
		bad("date", rec.Date, err.Error())
	}
	rec.Grade = get("grade")
	if rec.Grade == "" {
		bad("grade", "", "missing grade")
	}
	rec.TaxCategory = get("tax_category")

	// type
	switch Type(get("type")) {
	case TypeTradeIn, TypeBar:
		rec.Type = Type(get("type"))
	default:
		bad("type", get("type"), "type must be tradein or bar")
	}

	// optional strings
	rec.StoreID = get("store_id")
	rec.Channel = Channel(get("channel"))
	if rec.Channel != "" && rec.Channel != ChannelStore && rec.Channel != ChannelBank {
		bad("channel", string(rec.Channel), "channel must be store or bank")
	}
	rec.PriceLockDate = get("price_lock_date")
	if rec.PriceLockDate != "" {
		if err := checkDate(rec.PriceLockDate); err != nil {
			bad("price_lock_date", rec.PriceLockDate, err.Error())
		}
	}

	// numeric optionals (empty -> zero, which is valid for genuine optionals)
	rec.OldWeight = parseNum(get("old_weight"), "old_weight", &perrs, lineNo, false)
	rec.NewWeight = parseNum(get("new_weight"), "new_weight", &perrs, lineNo, false)
	rec.BarWeight = parseNum(get("bar_weight"), "bar_weight", &perrs, lineNo, false)
	rec.UnitPrice = parseNum(get("unit_price"), "unit_price", &perrs, lineNo, false)
	rec.WorkFeeOverride = parseNum(get("work_fee_rate"), "work_fee_rate", &perrs, lineNo, false)
	rec.LossRateOverride = parseNum(get("loss_rate"), "loss_rate", &perrs, lineNo, false)

	// recorded_amount is required and must parse
	ra := get("recorded_amount")
	if ra == "" {
		bad("recorded_amount", "", "missing recorded_amount")
	} else {
		v, err := fixed.Parse(ra)
		if err != nil {
			bad("recorded_amount", ra, err.Error())
		} else {
			rec.RecordedAmount = v
		}
	}

	// type-specific weight requirements
	if len(perrs) == 0 {
		switch rec.Type {
		case TypeTradeIn:
			if !rec.OldWeight.IsPositive() {
				bad("old_weight", get("old_weight"), "tradein requires old_weight > 0")
			}
			if !rec.NewWeight.IsPositive() {
				bad("new_weight", get("new_weight"), "tradein requires new_weight > 0")
			}
		case TypeBar:
			if !rec.BarWeight.IsPositive() {
				bad("bar_weight", get("bar_weight"), "bar requires bar_weight > 0")
			}
		}
	}

	return rec, perrs
}

func parseNum(s, field string, perrs *[]ParseError, lineNo int, required bool) fixed.Decimal {
	if s == "" {
		if required {
			*perrs = append(*perrs, ParseError{LineNo: lineNo, Field: field, Value: "", Reason: "missing " + field})
		}
		return fixed.Zero
	}
	v, err := fixed.Parse(s)
	if err != nil {
		*perrs = append(*perrs, ParseError{LineNo: lineNo, Field: field, Value: s, Reason: err.Error()})
		return fixed.Zero
	}
	return v
}

func checkDate(s string) error {
	if s == "" {
		return fmt.Errorf("missing date")
	}
	if _, err := time.Parse("2006-01-02", s); err != nil {
		return fmt.Errorf("invalid date %q", s)
	}
	return nil
}

// Columns returns the canonical column order, useful for generating sample
// input files in tests and documentation.
func Columns() []string {
	return append(append([]string{}, requiredColumns...), optionalColumns...)
}
