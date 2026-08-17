package calc

import (
	"testing"

	"github.com/goldrecon/goldrecon/internal/fixed"
)

func TestComputeTradeIn(t *testing.T) {
	r := ComputeTradeIn(Inputs{
		OldWeight:   fixed.MustParse("10.0000"),
		NewWeight:   fixed.MustParse("12.0000"),
		Price:       fixed.MustParse("751.00"),
		LossRate:    fixed.MustParse("0.005"),
		WorkFeeRate: fixed.MustParse("12.00"),
		TaxRate:     fixed.MustParse("0.13"),
	})
	if r.OldGoldValue.String() != "7472.45" {
		t.Errorf("OldGoldValue = %s", r.OldGoldValue.String())
	}
	if r.GrossDiff.String() != "1539.55" {
		t.Errorf("GrossDiff = %s", r.GrossDiff.String())
	}
	if r.TaxAmount.StringN(4) != "218.8615" {
		t.Errorf("TaxAmount = %s", r.TaxAmount.StringN(4))
	}
	if r.NetPayable.StringN(4) != "1902.4115" {
		t.Errorf("NetPayable = %s", r.NetPayable.StringN(4))
	}
}

func TestComputeBar(t *testing.T) {
	r := ComputeBar(Inputs{
		BarWeight:   fixed.MustParse("20.0000"),
		Price:       fixed.MustParse("761.00"),
		WorkFeeRate: fixed.MustParse("15.00"),
		TaxRate:     fixed.MustParse("0.13"),
	})
	if r.NewGoldValue.String() != "15220.00" {
		t.Errorf("NewGoldValue = %s", r.NewGoldValue.String())
	}
	if r.TaxAmount.String() != "2017.60" {
		t.Errorf("TaxAmount = %s", r.TaxAmount.String())
	}
	if r.NetPayable.String() != "17537.60" {
		t.Errorf("NetPayable = %s", r.NetPayable.String())
	}
}

func TestComputeTaxOnlyOnPayableSide(t *testing.T) {
	// old gold heavier than new => store returns; no tax should apply.
	r := ComputeTradeIn(Inputs{
		OldWeight:   fixed.MustParse("20.0000"),
		NewWeight:   fixed.MustParse("5.0000"),
		Price:       fixed.MustParse("751.00"),
		LossRate:    fixed.MustParse("0.005"),
		WorkFeeRate: fixed.MustParse("12.00"),
		TaxRate:     fixed.MustParse("0.13"),
	})
	if !r.GrossDiff.IsNegative() {
		t.Fatalf("GrossDiff should be negative, got %s", r.GrossDiff.String())
	}
	if !r.TaxAmount.IsZero() {
		t.Errorf("TaxAmount should be 0, got %s", r.TaxAmount.String())
	}
	if r.NetPayable.StringN(2) != "-11129.90" {
		t.Errorf("NetPayable = %s", r.NetPayable.StringN(2))
	}
}

func TestComputePrecision(t *testing.T) {
	// Values that floating point would misrepresent; fixed point must be exact.
	price := fixed.MustParse("0.10")
	w := fixed.MustParse("0.20")
	r := ComputeBar(Inputs{
		BarWeight:   w,
		Price:       price,
		WorkFeeRate: fixed.Zero,
		TaxRate:     fixed.Zero,
	})
	// 0.20 * 0.10 = 0.02 exactly
	if r.NetPayable.StringN(6) != "0.020000" {
		t.Errorf("NetPayable = %s, want 0.020000", r.NetPayable.StringN(6))
	}
}
