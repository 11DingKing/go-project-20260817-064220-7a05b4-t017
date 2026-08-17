// Package config loads and validates the runtime parameters used to settle
// gold trade-in and gold-bar transactions: the daily intraday price windows
// per fineness grade, the loss (depreciation) rates, the per-gram work-fee
// standards, the tax rates under the current tax policy, and the tolerances
// used to decide whether a recorded amount or price is out of bounds.
package config

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/goldrecon/goldrecon/internal/fixed"
)

// PriceWindow describes the intraday price band for one fineness grade on one
// date. Close is the price used for settlement when a record does not carry
// its own unit price; Min/Max bound the allowed fluctuation window.
type PriceWindow struct {
	Open  fixed.Decimal `json:"open"`
	Close fixed.Decimal `json:"close"`
	Min   fixed.Decimal `json:"min"`
	Max   fixed.Decimal `json:"max"`
}

// Config is the fully validated runtime configuration.
type Config struct {
	// Prices maps "date" -> "grade" -> window.
	Prices map[string]map[string]PriceWindow `json:"prices"`
	// LossRates maps "grade" -> loss rate (e.g. 0.005 = 0.5%).
	LossRates map[string]fixed.Decimal `json:"loss_rates"`
	// WorkFee maps "grade" -> yuan per gram of craftsmanship fee.
	WorkFee map[string]fixed.Decimal `json:"work_fee"`
	// TaxRates maps "tax category" -> rate (e.g. "standard": 0.13).
	TaxRates map[string]fixed.Decimal `json:"tax_rates"`
	// DefaultTax is the category used when a record omits tax_category.
	DefaultTax string `json:"default_tax"`
	// PriceTolerance is the allowed deviation of a recorded unit price from
	// the day's [Min,Max] window before PRICE_OUT_OF_BOUNDS is raised.
	PriceTolerance fixed.Decimal `json:"price_tolerance"`
	// AmountTolerance is the allowed deviation between the recomputed and
	// recorded settlement amount before WEIGHT_MISMATCH is raised.
	AmountTolerance fixed.Decimal `json:"amount_tolerance"`
}

// Load reads, parses and validates a JSON config from path.
func Load(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("config: open %s: %w", path, err)
	}
	defer f.Close()
	return LoadFromReader(f)
}

// LoadFromReader reads and validates a JSON config from r.
func LoadFromReader(r io.Reader) (*Config, error) {
	var c Config
	dec := json.NewDecoder(r)
	dec.UseNumber()
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("config: decode: %w", err)
	}
	if c.DefaultTax == "" {
		// fall back to whichever category carries the standard rate
		for name := range c.TaxRates {
			c.DefaultTax = name
			break
		}
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

// PriceFor returns the price window for a date/grade pair.
func (c *Config) PriceFor(date, grade string) (PriceWindow, bool) {
	day, ok := c.Prices[date]
	if !ok {
		return PriceWindow{}, false
	}
	w, ok := day[grade]
	return w, ok
}

// LossRateFor returns the loss rate for a grade.
func (c *Config) LossRateFor(grade string) (fixed.Decimal, bool) {
	r, ok := c.LossRates[grade]
	return r, ok
}

// WorkFeeFor returns the per-gram work fee for a grade.
func (c *Config) WorkFeeFor(grade string) (fixed.Decimal, bool) {
	w, ok := c.WorkFee[grade]
	return w, ok
}

// TaxRateFor returns the tax rate for a category, falling back to DefaultTax.
func (c *Config) TaxRateFor(category string) (fixed.Decimal, string, bool) {
	if category == "" {
		category = c.DefaultTax
	}
	r, ok := c.TaxRates[category]
	return r, category, ok
}

// Grades returns the set of grades that have both a loss rate and a work fee.
func (c *Config) Grades() []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(c.LossRates))
	for g := range c.LossRates {
		if _, ok := c.WorkFee[g]; ok && !seen[g] {
			seen[g] = true
			out = append(out, g)
		}
	}
	return out
}

// validateDate ensures a string is a calendar date in YYYY-MM-DD form.
func validateDate(s string) error {
	if _, err := time.Parse("2006-01-02", s); err != nil {
		return fmt.Errorf("invalid date %q", s)
	}
	return nil
}
