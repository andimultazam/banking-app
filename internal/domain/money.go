package domain

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"golang.org/x/text/currency"
)

// Currency is an ISO 4217 alphabetic code, e.g. "USD".
type Currency string

const (
	// scale is the number of minor units stored per whole currency unit.
	// 1 USD is stored as 1_000_000.
	scale = 1_000_000
	// fracDigits is the number of decimal digits scale can represent exactly.
	fracDigits = 6
)

var (
	ErrInvalidMoney     = errors.New("invalid money")
	ErrInvalidCurrency  = errors.New("invalid currency")
	ErrCurrencyMismatch = errors.New("currency mismatch")
	ErrOverflow         = errors.New("amount overflow")
)

// Money is an exact amount of a single currency. The zero value is not a
// usable amount: it carries an empty currency and will not combine with any
// real Money.
type Money struct {
	amount   int64 // in units of 1/scale
	currency Currency
}

// NewMoney builds Money from an amount already expressed in 1/scale units.
func NewMoney(amount int64, currency Currency) (Money, error) {
	c, err := ParseCurrency(string(currency))
	if err != nil {
		return Money{}, err
	}
	return Money{amount: amount, currency: c}, nil
}

// ParseCurrency validates an ISO 4217 alphabetic code. The code must be
// uppercase, must appear in the ISO 4217 table, and must denote an actual
// currency: XXX ("no currency") and XTS ("reserved for testing") are refused.
func ParseCurrency(s string) (Currency, error) {
	invalid := func() (Currency, error) { return "", fmt.Errorf("%w: %q", ErrInvalidCurrency, s) }

	// ParseISO accepts lowercase; String always emits uppercase, so require it
	// here too and keep one spelling per currency.
	if len(s) != 3 || strings.ToUpper(s) != s {
		return invalid()
	}
	if _, err := currency.ParseISO(s); err != nil {
		return invalid()
	}
	if s == "XXX" || s == "XTS" {
		return invalid()
	}
	return Currency(s), nil
}

// ParseMoney reads the format produced by String: an amount, a space, and a
// currency code, e.g. "-1234.56 USD". At most six decimal digits are allowed.
func ParseMoney(s string) (Money, error) {
	amountStr, currStr, ok := strings.Cut(strings.TrimSpace(s), " ")
	if !ok {
		return Money{}, fmt.Errorf("%w: %q", ErrInvalidMoney, s)
	}
	currency, err := ParseCurrency(strings.TrimSpace(currStr))
	if err != nil {
		return Money{}, err
	}
	amount, err := parseAmount(amountStr)
	if err != nil {
		return Money{}, err
	}
	return Money{amount: amount, currency: currency}, nil
}

func parseAmount(s string) (int64, error) {
	fail := func() (int64, error) { return 0, fmt.Errorf("%w: %q", ErrInvalidMoney, s) }

	neg := false
	switch {
	case strings.HasPrefix(s, "-"):
		neg, s = true, s[1:]
	case strings.HasPrefix(s, "+"):
		s = s[1:]
	}

	whole, frac, hasDot := strings.Cut(s, ".")
	if whole == "" || (hasDot && frac == "") || len(frac) > fracDigits {
		return fail()
	}

	// ParseUint rejects signs, spaces, underscores and non-digits for us.
	units, err := strconv.ParseUint(whole, 10, 63)
	if err != nil {
		if errors.Is(err, strconv.ErrRange) {
			return 0, fmt.Errorf("%w: %q", ErrOverflow, s)
		}
		return fail()
	}
	var minor uint64
	if hasDot {
		if minor, err = strconv.ParseUint(frac+strings.Repeat("0", fracDigits-len(frac)), 10, 63); err != nil {
			return fail()
		}
	}

	if units > (math.MaxInt64-minor)/scale {
		return 0, fmt.Errorf("%w: %q", ErrOverflow, s)
	}
	total := int64(units*scale + minor)
	if neg {
		total = -total
	}
	return total, nil
}

// String renders the amount with at least two and at most six decimals,
// followed by the currency code. It round-trips through ParseMoney.
func (m Money) String() string {
	units, minor := m.amount/scale, m.amount%scale
	sign := ""
	if m.amount < 0 {
		sign, units, minor = "-", -units, -minor
	}
	digits := strings.TrimRight(fmt.Sprintf("%0*d", fracDigits, minor), "0")
	for len(digits) < 2 {
		digits += "0"
	}
	return fmt.Sprintf("%s%d.%s %s", sign, units, digits, m.currency)
}

// Amount returns the raw amount in 1/scale units.
func (m Money) Amount() int64 { return m.amount }

// Currency returns the currency code.
func (m Money) Currency() Currency { return m.currency }

// Add returns m+o. Both must share a currency.
func (m Money) Add(o Money) (Money, error) {
	if m.currency != o.currency {
		return Money{}, fmt.Errorf("%w: %s vs %s", ErrCurrencyMismatch, m.currency, o.currency)
	}
	sum := m.amount + o.amount
	// Overflow iff both operands share a sign the result does not.
	if (m.amount > 0 && o.amount > 0 && sum < 0) || (m.amount < 0 && o.amount < 0 && sum >= 0) {
		return Money{}, fmt.Errorf("%w: %s + %s", ErrOverflow, m, o)
	}
	return Money{amount: sum, currency: m.currency}, nil
}

// Sub returns m-o. Both must share a currency.
func (m Money) Sub(o Money) (Money, error) {
	if o.amount == math.MinInt64 {
		return Money{}, fmt.Errorf("%w: %s - %s", ErrOverflow, m, o)
	}
	return m.Add(Money{amount: -o.amount, currency: o.currency})
}

// Neg returns -m. The most negative amount has no positive counterpart, so it
// is reported as an overflow rather than silently staying negative.
func (m Money) Neg() (Money, error) {
	if m.amount == math.MinInt64 {
		return Money{}, fmt.Errorf("%w: -(%s)", ErrOverflow, m)
	}
	return Money{amount: -m.amount, currency: m.currency}, nil
}

// Cmp reports -1 if m < o, 0 if equal, +1 if m > o. Currencies must match.
func (m Money) Cmp(o Money) (int, error) {
	if m.currency != o.currency {
		return 0, fmt.Errorf("%w: %s vs %s", ErrCurrencyMismatch, m.currency, o.currency)
	}
	switch {
	case m.amount < o.amount:
		return -1, nil
	case m.amount > o.amount:
		return 1, nil
	}
	return 0, nil
}

// IsZero reports whether the amount is zero, regardless of currency.
func (m Money) IsZero() bool { return m.amount == 0 }
