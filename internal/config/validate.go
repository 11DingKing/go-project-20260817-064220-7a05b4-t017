package config

import (
	"fmt"

	"github.com/goldrecon/goldrecon/internal/fixed"
)

// Validate checks the internal consistency of the configuration. It returns an
// error describing the first problem encountered.
func (c *Config) Validate() error {
	if len(c.Prices) == 0 {
		return fmt.Errorf("config: no prices configured")
	}
	for date, grades := range c.Prices {
		if err := validateDate(date); err != nil {
			return fmt.Errorf("config: price key %w", err)
		}
		for grade, w := range grades {
			if grade == "" {
				return fmt.Errorf("config: empty grade for date %s", date)
			}
			if err := validateWindow(grade, w); err != nil {
				return err
			}
			if _, ok := c.LossRates[grade]; !ok {
				return fmt.Errorf("config: grade %q has prices but no loss rate", grade)
			}
			if _, ok := c.WorkFee[grade]; !ok {
				return fmt.Errorf("config: grade %q has prices but no work fee", grade)
			}
		}
	}
	for grade, r := range c.LossRates {
		if r.IsNegative() || r.Cmp(fixed.FromInt(1)) > 0 {
			return fmt.Errorf("config: loss rate for %q must be in [0,1], got %s", grade, r.String())
		}
	}
	for grade, w := range c.WorkFee {
		if w.IsNegative() {
			return fmt.Errorf("config: work fee for %q must be >= 0, got %s", grade, w.String())
		}
	}
	for name, r := range c.TaxRates {
		if r.IsNegative() || r.Cmp(fixed.FromInt(1)) > 0 {
			return fmt.Errorf("config: tax rate %q must be in [0,1], got %s", name, r.String())
		}
	}
	if c.DefaultTax != "" {
		if _, ok := c.TaxRates[c.DefaultTax]; !ok {
			return fmt.Errorf("config: default_tax %q not in tax_rates", c.DefaultTax)
		}
	}
	if c.PriceTolerance.IsNegative() {
		return fmt.Errorf("config: price_tolerance must be >= 0")
	}
	if c.AmountTolerance.IsNegative() {
		return fmt.Errorf("config: amount_tolerance must be >= 0")
	}
	return nil
}

func validateWindow(grade string, w PriceWindow) error {
	if !w.Min.IsPositive() || !w.Max.IsPositive() {
		return fmt.Errorf("config: grade %q window min/max must be positive", grade)
	}
	if w.Min.Cmp(w.Max) > 0 {
		return fmt.Errorf("config: grade %q window min > max", grade)
	}
	if w.Open.Cmp(w.Min) < 0 || w.Open.Cmp(w.Max) > 0 {
		return fmt.Errorf("config: grade %q open outside window", grade)
	}
	if w.Close.Cmp(w.Min) < 0 || w.Close.Cmp(w.Max) > 0 {
		return fmt.Errorf("config: grade %q close outside window", grade)
	}
	return nil
}
