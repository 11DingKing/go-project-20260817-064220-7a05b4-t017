// Package model holds the reporting types shared by the state and
// reconciliation packages: exceptions, per-line results, totals and the final
// report. Keeping them here breaks what would otherwise be an import cycle
// between state (which persists results) and recon (which produces them).
package model

import (
	"time"

	"github.com/goldrecon/goldrecon/internal/fixed"
)

// ExceptionCode identifies a class of problem detected for a transaction.
type ExceptionCode string

const (
	CodeWeightMismatch    ExceptionCode = "WEIGHT_MISMATCH"
	CodeDuplicateOrder    ExceptionCode = "DUPLICATE_ORDER"
	CodePriceOutOfBounds  ExceptionCode = "PRICE_OUT_OF_BOUNDS"
	CodePriceLockConflict ExceptionCode = "PRICE_LOCK_CONFLICT"
	CodeParseError        ExceptionCode = "PARSE_ERROR"
	CodeUnknownGrade      ExceptionCode = "UNKNOWN_GRADE"
	CodeMissingPrice      ExceptionCode = "MISSING_PRICE"
	CodeUnknownTax        ExceptionCode = "UNKNOWN_TAX"
)

// Exception describes one problem found for one transaction line.
type Exception struct {
	OrderNo string        `json:"order_no,omitempty"`
	LineNo  int           `json:"line_no"`
	Code    ExceptionCode `json:"code"`
	Message string        `json:"message"`
	Detail  string        `json:"detail,omitempty"`
}

// LineStatus is the disposition of one input line.
type LineStatus string

const (
	StatusOK         LineStatus = "ok"
	StatusException  LineStatus = "exception"
	StatusSkipped    LineStatus = "skipped"
	StatusDuplicate  LineStatus = "duplicate"
	StatusParseError LineStatus = "parse_error"
	StatusDeferred   LineStatus = "deferred"
	StatusPending    LineStatus = "pending"
)

// LineResult is the per-line view in the reconciliation statement.
type LineResult struct {
	LineNo         int           `json:"line_no"`
	OrderNo        string        `json:"order_no"`
	Type           string        `json:"type,omitempty"`
	Status         LineStatus    `json:"status"`
	NetPayable     fixed.Decimal `json:"net_payable"`
	RecordedAmount fixed.Decimal `json:"recorded_amount"`
	Diff           fixed.Decimal `json:"diff"`
	Exceptions     []Exception   `json:"exceptions,omitempty"`
}

// Totals aggregates a run.
type Totals struct {
	TotalLines           int           `json:"total_lines"`
	OK                   int           `json:"ok"`
	SettledWithException int           `json:"settled_with_exception"`
	Deferred             int           `json:"deferred"`
	Duplicates           int           `json:"duplicates"`
	ParseErrors          int           `json:"parse_errors"`
	Skipped              int           `json:"skipped"`
	Exceptions           int           `json:"exceptions"`
	TotalNetPayable      fixed.Decimal `json:"total_net_payable"`
	TotalRecorded        fixed.Decimal `json:"total_recorded"`
	TotalDiff            fixed.Decimal `json:"total_diff"`
}

// Report is the full reconciliation output.
type Report struct {
	RunID       string       `json:"run_id"`
	InputFile   string       `json:"input_file"`
	InputHash   string       `json:"input_hash"`
	Status      string       `json:"status"`
	GeneratedAt time.Time    `json:"generated_at"`
	Totals      Totals       `json:"totals"`
	Results     []LineResult `json:"results"`
	Exceptions  []Exception  `json:"exceptions"`
}

// HasExceptions reports whether the report contains any exception.
func (r *Report) HasExceptions() bool {
	return len(r.Exceptions) > 0 || r.Totals.Exceptions > 0
}
