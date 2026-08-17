// Package calc implements the settlement arithmetic that recomputes the
// correct payable for a single transaction from its weight components, the
// settled price, the loss rate, the work-fee rate and the tax rate.
//
// The arithmetic is deliberately pure and stateless so it can be exercised
// independently of parsing, configuration resolution and state management.
package calc

import "github.com/goldrecon/goldrecon/internal/fixed"

// Result holds the recomputed settlement of one transaction.
type Result struct {
	OldGoldValue  fixed.Decimal `json:"old_gold_value"`
	NewGoldValue  fixed.Decimal `json:"new_gold_value"`
	GrossDiff     fixed.Decimal `json:"gross_diff"`
	WorkFeeAmount fixed.Decimal `json:"work_fee_amount"`
	TaxableBase   fixed.Decimal `json:"taxable_base"`
	TaxAmount     fixed.Decimal `json:"tax_amount"`
	NetPayable    fixed.Decimal `json:"net_payable"`
	SettledPrice  fixed.Decimal `json:"settled_price"`
	SettledWeight fixed.Decimal `json:"settled_weight"`
}

// Inputs collects the resolved parameters for one record. WorkFeeRate and
// TaxRate apply to the customer-pay side of the settlement.
type Inputs struct {
	OldWeight   fixed.Decimal
	NewWeight   fixed.Decimal
	BarWeight   fixed.Decimal
	Price       fixed.Decimal
	LossRate    fixed.Decimal
	WorkFeeRate fixed.Decimal
	TaxRate     fixed.Decimal
}

// one is the decimal 1.0 used to compute (1 - lossRate).
var one = fixed.FromInt(1)

// ComputeTradeIn settles a trade-in transaction.
//
//	oldEff = OldWeight * (1 - LossRate)
//	oldValue = oldEff * Price
//	newValue = NewWeight * Price
//	gross = newValue - oldValue            (positive => customer pays)
//	workFee = NewWeight * WorkFeeRate
//	taxable = max(0, gross + workFee)       (tax only on the payable side)
//	tax = taxable * TaxRate
//	net = gross + workFee + tax
func ComputeTradeIn(in Inputs) Result {
	effectiveRate := one.Sub(in.LossRate)
	oldEff := in.OldWeight.Mul(effectiveRate)
	oldValue := oldEff.Mul(in.Price)
	newValue := in.NewWeight.Mul(in.Price)
	gross := newValue.Sub(oldValue)
	workFee := in.NewWeight.Mul(in.WorkFeeRate)
	base := gross.Add(workFee)
	taxable := base
	if taxable.IsNegative() {
		taxable = fixed.Zero
	}
	tax := taxable.Mul(in.TaxRate)
	net := gross.Add(workFee).Add(tax)
	return Result{
		OldGoldValue:  oldValue,
		NewGoldValue:  newValue,
		GrossDiff:     gross,
		WorkFeeAmount: workFee,
		TaxableBase:   taxable,
		TaxAmount:     tax,
		NetPayable:    net,
		SettledPrice:  in.Price,
		SettledWeight: in.NewWeight,
	}
}

// ComputeBar settles a gold-bar sale.
//
//	goldValue = BarWeight * Price
//	workFee = BarWeight * WorkFeeRate
//	taxable = goldValue + workFee
//	tax = taxable * TaxRate
//	net = goldValue + workFee + tax
func ComputeBar(in Inputs) Result {
	goldValue := in.BarWeight.Mul(in.Price)
	workFee := in.BarWeight.Mul(in.WorkFeeRate)
	taxable := goldValue.Add(workFee)
	tax := taxable.Mul(in.TaxRate)
	net := goldValue.Add(workFee).Add(tax)
	return Result{
		OldGoldValue:  fixed.Zero,
		NewGoldValue:  goldValue,
		GrossDiff:     goldValue,
		WorkFeeAmount: workFee,
		TaxableBase:   taxable,
		TaxAmount:     tax,
		NetPayable:    net,
		SettledPrice:  in.Price,
		SettledWeight: in.BarWeight,
	}
}
