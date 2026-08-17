// Package record defines the transaction record schema and the parser that
// turns a store- or bank-exported tab-separated ledger into typed records.
//
// The parser never silently discards a line: a line that cannot be parsed is
// reported as a ParseError carrying the line number, offending field and a
// human-readable reason, so the reconciliation stage can surface it in the
// exception list instead of losing it.
package record

import "github.com/goldrecon/goldrecon/internal/fixed"

// Type enumerates the supported transaction kinds.
type Type string

const (
	// TypeTradeIn is a trade-in (以旧换新): old gold is surrendered against
	// new gold or bars and the price difference is settled.
	TypeTradeIn Type = "tradein"
	// TypeBar is a straight gold-bar sale (金条销售).
	TypeBar Type = "bar"
)

// Channel enumerates the sales channel.
type Channel string

const (
	ChannelStore Channel = "store"
	ChannelBank  Channel = "bank"
)

// Record is a single normalized transaction line.
type Record struct {
	OrderNo          string        `json:"order_no"`
	Date             string        `json:"date"`
	Type             Type          `json:"type"`
	StoreID          string        `json:"store_id"`
	Channel          Channel       `json:"channel"`
	Grade            string        `json:"grade"`
	OldWeight        fixed.Decimal `json:"old_weight"`
	NewWeight        fixed.Decimal `json:"new_weight"`
	BarWeight        fixed.Decimal `json:"bar_weight"`
	UnitPrice        fixed.Decimal `json:"unit_price"`
	WorkFeeOverride  fixed.Decimal `json:"work_fee_rate"`
	LossRateOverride fixed.Decimal `json:"loss_rate"`
	TaxCategory      string        `json:"tax_category"`
	RecordedAmount   fixed.Decimal `json:"recorded_amount"`
	PriceLockDate    string        `json:"price_lock_date"`
	LineNo           int           `json:"-"`
}

// ParseError describes a single line that could not be turned into a Record.
type ParseError struct {
	LineNo int    `json:"line_no"`
	Field  string `json:"field"`
	Value  string `json:"value"`
	Reason string `json:"reason"`
}

// Error implements error.
func (e ParseError) Error() string {
	return e.Reason
}
