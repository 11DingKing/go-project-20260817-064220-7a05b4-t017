package config

import (
	"strings"
	"testing"

	"github.com/goldrecon/goldrecon/internal/fixed"
)

const validConfig = `{
  "prices": {
    "2026-08-17": {
      "AU999": {"open":"750.00","close":"751.00","min":"748.00","max":"754.00"},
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

func TestLoadValidConfig(t *testing.T) {
	c, err := LoadFromReader(strings.NewReader(validConfig))
	if err != nil {
		t.Fatal(err)
	}
	w, ok := c.PriceFor("2026-08-17", "AU999")
	if !ok || w.Close.String() != "751.00" {
		t.Errorf("PriceFor mismatch: %+v ok=%v", w, ok)
	}
	r, ok := c.LossRateFor("AU999")
	if !ok || r.String() != "0.01" {
		t.Errorf("LossRateFor = %s ok=%v", r.String(), ok)
	}
	tr, name, ok := c.TaxRateFor("")
	if !ok || name != "standard" || tr.String() != "0.13" {
		t.Errorf("TaxRateFor default = %s %s ok=%v", tr.String(), name, ok)
	}
	if g := c.Grades(); len(g) != 2 {
		t.Errorf("Grades = %v", g)
	}
}

func TestValidateConfigErrors(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Config)
		want   string
	}{
		{"min>max", func(c *Config) {
			c.Prices["2026-08-17"]["AU999"] = PriceWindow{
				Open: fixed.MustParse("750"), Close: fixed.MustParse("751"),
				Min: fixed.MustParse("754"), Max: fixed.MustParse("748"),
			}
		}, "min > max"},
		{"missing loss rate", func(c *Config) {
			delete(c.LossRates, "AU9999")
		}, "no loss rate"},
		{"bad tax rate", func(c *Config) {
			c.TaxRates["standard"] = fixed.MustParse("1.5")
		}, "must be in [0,1]"},
		{"bad date", func(c *Config) {
			c.Prices["2026/08/17"] = c.Prices["2026-08-17"]
			delete(c.Prices, "2026-08-17")
		}, "invalid date"},
		{"close outside window", func(c *Config) {
			c.Prices["2026-08-17"]["AU999"] = PriceWindow{
				Open: fixed.MustParse("750"), Close: fixed.MustParse("999"),
				Min: fixed.MustParse("748"), Max: fixed.MustParse("754"),
			}
		}, "close outside window"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := LoadFromReader(strings.NewReader(validConfig))
			if err != nil {
				t.Fatal(err)
			}
			tc.mutate(c)
			err = c.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Validate() err=%v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestLoadInvalidJSON(t *testing.T) {
	if _, err := LoadFromReader(strings.NewReader("{not json")); err == nil {
		t.Fatal("expected decode error")
	}
	if _, err := LoadFromReader(strings.NewReader(`{}`)); err == nil {
		t.Fatal("expected validation error for empty config")
	}
}
