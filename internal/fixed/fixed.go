// Package fixed implements a fixed-point decimal type used for gold weight,
// price and money calculations. All values are stored as signed 64-bit integers
// representing the value multiplied by 1_000_000 (micro-units), which avoids
// the rounding errors of floating point while keeping enough precision for
// gram-level gold (microgram) and cent-level currency (1/100 yuan) accounting.
package fixed

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Scale is the number of fractional digits carried by every Decimal.
const Scale int64 = 1_000_000

// Decimal is a fixed-point number with Scale fractional digits.
type Decimal struct{ v int64 }

// Zero is the additive identity.
var Zero = Decimal{}

// FromInt creates a Decimal from a plain integer.
func FromInt(n int64) Decimal { return Decimal{v: n * Scale} }

// FromMicro creates a Decimal from a value already expressed in micro-units.
func FromMicro(v int64) Decimal { return Decimal{v: v} }

// Micro returns the underlying micro-unit value.
func (d Decimal) Micro() int64 { return d.v }

// MustParse panics if Parse fails. Intended for tests and constants.
func MustParse(s string) Decimal {
	d, err := Parse(s)
	if err != nil {
		panic(err)
	}
	return d
}

// Parse converts a decimal string such as "750.25", "-0.005" or "12" into a
// Decimal. Fractions longer than Scale digits are rounded half-up.
func Parse(s string) (Decimal, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Zero, fmt.Errorf("fixed: empty number")
	}
	neg := false
	switch s[0] {
	case '-':
		neg = true
		s = s[1:]
	case '+':
		s = s[1:]
	}
	if s == "" {
		return Zero, fmt.Errorf("fixed: invalid number %q", s)
	}
	intPart, fracPart := s, ""
	if i := strings.IndexByte(s, '.'); i >= 0 {
		intPart, fracPart = s[:i], s[i+1:]
	}
	if intPart == "" {
		intPart = "0"
	}
	if !allDigits(intPart) || (fracPart != "" && !allDigits(fracPart)) {
		return Zero, fmt.Errorf("fixed: invalid number %q", s)
	}
	iv, err := strconv.ParseInt(intPart, 10, 64)
	if err != nil {
		return Zero, fmt.Errorf("fixed: invalid number %q: %w", s, err)
	}
	frac, roundUp := normalizeFrac(fracPart)
	v := iv*Scale + frac
	if roundUp {
		v++
	}
	if neg {
		v = -v
	}
	return Decimal{v: v}, nil
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// normalizeFrac pads or truncates the fractional part to Scale digits and reports
// whether the truncated remainder should round the last kept digit up.
func normalizeFrac(frac string) (int64, bool) {
	if len(frac) > 6 {
		roundUp := frac[6] >= '5'
		frac = frac[:6]
		fv, _ := strconv.ParseInt(frac, 10, 64)
		return fv, roundUp
	}
	frac = frac + strings.Repeat("0", 6-len(frac))
	fv, _ := strconv.ParseInt(frac, 10, 64)
	return fv, false
}

// String formats the value with two fractional digits (cent precision), which
// is the default business precision for money and gram weight.
func (d Decimal) String() string { return d.StringN(2) }

// StringN formats the value with n fractional digits, rounding half-up.
func (d Decimal) StringN(n int) string {
	if n < 0 {
		n = 0
	}
	if n > 6 {
		n = 6
	}
	neg := d.v < 0
	v := d.v
	if neg {
		v = -v
	}
	if n < 6 {
		div := pow10(6 - n)
		v = (v + div/2) / div
	}
	ip := v / pow10(n)
	fp := v % pow10(n)
	sign := ""
	if neg && (ip != 0 || fp != 0) {
		sign = "-"
	}
	if n == 0 {
		return fmt.Sprintf("%s%d", sign, ip)
	}
	return fmt.Sprintf("%s%d.%0*d", sign, ip, n, fp)
}

func pow10(k int) int64 {
	r := int64(1)
	for i := 0; i < k; i++ {
		r *= 10
	}
	return r
}

// Add returns d+o.
func (d Decimal) Add(o Decimal) Decimal { return Decimal{v: d.v + o.v} }

// Sub returns d-o.
func (d Decimal) Sub(o Decimal) Decimal { return Decimal{v: d.v - o.v} }

// Neg returns -d.
func (d Decimal) Neg() Decimal { return Decimal{v: -d.v} }

// Abs returns the absolute value.
func (d Decimal) Abs() Decimal {
	if d.v < 0 {
		return Decimal{v: -d.v}
	}
	return d
}

// Mul returns d*o, rounded half-up to Scale digits.
func (d Decimal) Mul(o Decimal) Decimal {
	p := d.v * o.v
	if p >= 0 {
		return Decimal{v: (p + Scale/2) / Scale}
	}
	return Decimal{v: -((-p + Scale/2) / Scale)}
}

// MulInt multiplies d by a plain integer count (no fractional scaling).
func (d Decimal) MulInt(n int64) Decimal { return Decimal{v: d.v * n} }

// Div returns d/o, rounded half-up. It returns an error when o is zero.
func (d Decimal) Div(o Decimal) (Decimal, error) {
	if o.v == 0 {
		return Zero, fmt.Errorf("fixed: division by zero")
	}
	sign := int64(1)
	if (d.v < 0) != (o.v < 0) {
		sign = -1
	}
	a := d.v
	if a < 0 {
		a = -a
	}
	b := o.v
	if b < 0 {
		b = -b
	}
	q := (a*Scale + b/2) / b
	return Decimal{v: sign * q}, nil
}

// Cmp returns -1, 0 or 1 depending on whether d is less than, equal to or
// greater than o.
func (d Decimal) Cmp(o Decimal) int {
	switch {
	case d.v < o.v:
		return -1
	case d.v > o.v:
		return 1
	default:
		return 0
	}
}

// IsZero reports whether the value is zero.
func (d Decimal) IsZero() bool { return d.v == 0 }

// IsPositive reports whether the value is strictly positive.
func (d Decimal) IsPositive() bool { return d.v > 0 }

// IsNegative reports whether the value is strictly negative.
func (d Decimal) IsNegative() bool { return d.v < 0 }

// MarshalJSON encodes the value losslessly as a six-decimal JSON string so
// that persisted state round-trips exactly without precision loss.
func (d Decimal) MarshalJSON() ([]byte, error) {
	return json.Marshal(d.StringN(6))
}

// UnmarshalJSON accepts either a JSON string or number.
func (d *Decimal) UnmarshalJSON(b []byte) error {
	s := string(b)
	if s == "null" || s == `""` {
		*d = Zero
		return nil
	}
	if len(s) > 0 && s[0] == '"' {
		s = s[1 : len(s)-1]
	}
	v, err := Parse(s)
	if err != nil {
		return fmt.Errorf("fixed: %w", err)
	}
	*d = v
	return nil
}
