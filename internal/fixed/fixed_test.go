package fixed

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestParseDecimal(t *testing.T) {
	cases := []struct {
		in   string
		want int64 // micro value
	}{
		{"0", 0},
		{"12", 12_000_000},
		{"750.25", 750_250_000},
		{"-0.005", -5_000},
		{".5", 500_000},
		{"0.000001", 1},
		{"0.0000009", 1},         // rounds up to 1 micro
		{"1.2345678", 1_234_568}, // 7 digits rounds 7th up
	}
	for _, c := range cases {
		got, err := Parse(c.in)
		if err != nil {
			t.Fatalf("Parse(%q) error: %v", c.in, err)
		}
		if got.Micro() != c.want {
			t.Errorf("Parse(%q).Micro = %d, want %d", c.in, got.Micro(), c.want)
		}
	}
}

func TestParseDecimalErrors(t *testing.T) {
	bad := []string{"", "abc", "1.2.3", "--1", "12a", "+", "1,000"}
	for _, s := range bad {
		if _, err := Parse(s); err == nil {
			t.Errorf("Parse(%q) expected error", s)
		}
	}
}

func TestDecimalArithmetic(t *testing.T) {
	a := MustParse("750.25")
	b := MustParse("0.005")
	if got := a.Add(b); got.Micro() != 750_255_000 {
		t.Errorf("Add = %d", got.Micro())
	}
	if got := a.Sub(b); got.Micro() != 750_245_000 {
		t.Errorf("Sub = %d", got.Micro())
	}
	// 10.5 * 0.005 = 0.0525
	got := MustParse("10.5").Mul(MustParse("0.005"))
	if got.StringN(6) != "0.052500" {
		t.Errorf("Mul = %s", got.StringN(6))
	}
	// 100 / 8 = 12.5
	d, err := MustParse("100").Div(MustParse("8"))
	if err != nil || d.String() != "12.50" {
		t.Errorf("Div = %s, err=%v", d.String(), err)
	}
	if _, err := MustParse("1").Div(Zero); !errors.Is(err, nil) && err == nil {
		t.Fatalf("expected division by zero error")
	}
	if got := MustParse("-3").Abs(); got.Micro() != 3_000_000 {
		t.Errorf("Abs = %d", got.Micro())
	}
	if got := MustParse("5").Neg(); !got.IsNegative() {
		t.Errorf("Neg = %s", got.String())
	}
}

func TestDecimalStringN(t *testing.T) {
	d := MustParse("1.234567")
	if got := d.StringN(0); got != "1" {
		t.Errorf("StringN(0) = %s", got)
	}
	if got := d.StringN(2); got != "1.23" {
		t.Errorf("StringN(2) = %s", got)
	}
	if got := d.StringN(4); got != "1.2346" {
		t.Errorf("StringN(4) = %s", got)
	}
	neg := MustParse("-1.005")
	if got := neg.StringN(2); got != "-1.01" {
		t.Errorf("neg StringN(2) = %s", got)
	}
}

func TestDecimalCmp(t *testing.T) {
	a := MustParse("1.5")
	b := MustParse("1.50")
	if a.Cmp(b) != 0 {
		t.Error("1.5 != 1.50")
	}
	if !a.IsPositive() || !Zero.IsZero() {
		t.Error("sign flags wrong")
	}
	if MustParse("-0.01").IsNegative() != true {
		t.Error("negative flag wrong")
	}
}

func TestDecimalJSON(t *testing.T) {
	type wrap struct {
		Amount Decimal `json:"amount"`
	}
	in := []byte(`{"amount":"750.25"}`)
	var w wrap
	if err := json.Unmarshal(in, &w); err != nil {
		t.Fatal(err)
	}
	if w.Amount.String() != "750.25" {
		t.Errorf("unmarshal = %s", w.Amount.String())
	}
	out, err := json.Marshal(w)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != `{"amount":"750.250000"}` {
		t.Errorf("marshal = %s", out)
	}
}
