package domain

import (
	"errors"
	"math"
	"testing"
)

func mustParse(t *testing.T, s string) Money {
	t.Helper()
	m, err := ParseMoney(s)
	if err != nil {
		t.Fatalf("ParseMoney(%q): %v", s, err)
	}
	return m
}

func TestParseMoney(t *testing.T) {
	tests := []struct {
		in       string
		amount   int64
		currency Currency
	}{
		{"0.00 USD", 0, "USD"},
		{"1.00 USD", 1_000_000, "USD"},
		{"12.34 USD", 12_340_000, "USD"},
		{"12.3 USD", 12_300_000, "USD"},
		{"0.000001 IDR", 1, "IDR"},
		{"-12.34 EUR", -12_340_000, "EUR"},
		{"+12.34 EUR", 12_340_000, "EUR"},
		{"12 JPY", 12_000_000, "JPY"},
		{"007.50 GBP", 7_500_000, "GBP"},
		{"  12.34   USD  ", 12_340_000, "USD"},
		{"9223372036854.775807 USD", math.MaxInt64, "USD"},
		{"-9223372036854.775807 USD", -math.MaxInt64, "USD"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			m, err := ParseMoney(tt.in)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if m.Amount() != tt.amount || m.Currency() != tt.currency {
				t.Errorf("got (%d, %s), want (%d, %s)", m.Amount(), m.Currency(), tt.amount, tt.currency)
			}
		})
	}
}

func TestParseMoneyErrors(t *testing.T) {
	tests := []struct {
		in   string
		want error
	}{
		{"", ErrInvalidMoney},
		{"12.34", ErrInvalidMoney},
		{"USD", ErrInvalidMoney},
		{"12.34 US", ErrInvalidCurrency},
		{"12.34 USDD", ErrInvalidCurrency},
		{"12.34 usd", ErrInvalidCurrency},
		{"12.34 U$D", ErrInvalidCurrency},
		{"12.34 ABC", ErrInvalidCurrency}, // well-formed but not ISO 4217
		{"12.34 BTC", ErrInvalidCurrency},
		{"12.34 XXX", ErrInvalidCurrency}, // ISO code for "no currency"
		{"12.34 XTS", ErrInvalidCurrency}, // ISO code reserved for testing
		{"12.34 123", ErrInvalidCurrency},
		{"abc USD", ErrInvalidMoney},
		{".34 USD", ErrInvalidMoney},
		{"12. USD", ErrInvalidMoney},
		{"12.3456789 USD", ErrInvalidMoney}, // more than six decimals
		{"1_000.00 USD", ErrInvalidMoney},
		{"1.0_0 USD", ErrInvalidMoney},
		{"1,000.00 USD", ErrInvalidMoney},
		{"12.34.56 USD", ErrInvalidMoney},
		{"--12.34 USD", ErrInvalidMoney},
		{"0x10 USD", ErrInvalidMoney},
		{"9223372036854.775808 USD", ErrOverflow},
		{"99999999999999999999 USD", ErrOverflow},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			if _, err := ParseMoney(tt.in); !errors.Is(err, tt.want) {
				t.Errorf("ParseMoney(%q) error = %v, want %v", tt.in, err, tt.want)
			}
		})
	}
}

func TestString(t *testing.T) {
	tests := []struct {
		amount   int64
		currency Currency
		want     string
	}{
		{0, "USD", "0.00 USD"},
		{1_000_000, "USD", "1.00 USD"},
		{12_340_000, "USD", "12.34 USD"},
		{12_300_000, "USD", "12.30 USD"},
		{1, "IDR", "0.000001 IDR"},
		{10, "IDR", "0.00001 IDR"},
		{1_500_000, "USD", "1.50 USD"},
		{1_234_567, "USD", "1.234567 USD"},
		{-1, "USD", "-0.000001 USD"},
		{-12_340_000, "EUR", "-12.34 EUR"},
		{-500_000, "EUR", "-0.50 EUR"},
		{math.MaxInt64, "USD", "9223372036854.775807 USD"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			m, err := NewMoney(tt.amount, tt.currency)
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			if got := m.String(); got != tt.want {
				t.Errorf("String() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRoundTrip(t *testing.T) {
	for _, s := range []string{
		"0.00 USD", "1.00 USD", "12.34 USD", "0.000001 IDR",
		"-12.34 EUR", "-0.000001 EUR", "9223372036854.775807 USD",
	} {
		if got := mustParse(t, s).String(); got != s {
			t.Errorf("round trip of %q = %q", s, got)
		}
	}
}

func TestAddSub(t *testing.T) {
	a := mustParse(t, "10.50 USD")
	b := mustParse(t, "0.25 USD")

	sum, err := a.Add(b)
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if got := sum.String(); got != "10.75 USD" {
		t.Errorf("Add = %q, want %q", got, "10.75 USD")
	}

	diff, err := a.Sub(b)
	if err != nil {
		t.Fatalf("Sub: %v", err)
	}
	if got := diff.String(); got != "10.25 USD" {
		t.Errorf("Sub = %q, want %q", got, "10.25 USD")
	}

	neg, err := b.Sub(a)
	if err != nil {
		t.Fatalf("Sub: %v", err)
	}
	if got := neg.String(); got != "-10.25 USD" {
		t.Errorf("Sub = %q, want %q", got, "-10.25 USD")
	}
}

func TestCurrencyMismatch(t *testing.T) {
	usd := mustParse(t, "1.00 USD")
	eur := mustParse(t, "1.00 EUR")

	if _, err := usd.Add(eur); !errors.Is(err, ErrCurrencyMismatch) {
		t.Errorf("Add error = %v, want ErrCurrencyMismatch", err)
	}
	if _, err := usd.Sub(eur); !errors.Is(err, ErrCurrencyMismatch) {
		t.Errorf("Sub error = %v, want ErrCurrencyMismatch", err)
	}
	if _, err := usd.Cmp(eur); !errors.Is(err, ErrCurrencyMismatch) {
		t.Errorf("Cmp error = %v, want ErrCurrencyMismatch", err)
	}
	// The zero value carries no currency and must not silently combine.
	if _, err := usd.Add(Money{}); !errors.Is(err, ErrCurrencyMismatch) {
		t.Errorf("Add(zero) error = %v, want ErrCurrencyMismatch", err)
	}
}

func TestOverflow(t *testing.T) {
	max, _ := NewMoney(math.MaxInt64, "USD")
	min, _ := NewMoney(math.MinInt64, "USD")
	one, _ := NewMoney(1, "USD")

	if _, err := max.Add(one); !errors.Is(err, ErrOverflow) {
		t.Errorf("max+1 error = %v, want ErrOverflow", err)
	}
	if _, err := min.Sub(one); !errors.Is(err, ErrOverflow) {
		t.Errorf("min-1 error = %v, want ErrOverflow", err)
	}
	if _, err := one.Sub(min); !errors.Is(err, ErrOverflow) {
		t.Errorf("1-min error = %v, want ErrOverflow", err)
	}
	if _, err := max.Add(max); !errors.Is(err, ErrOverflow) {
		t.Errorf("max+max error = %v, want ErrOverflow", err)
	}
	if _, err := min.Add(min); !errors.Is(err, ErrOverflow) {
		t.Errorf("min+min error = %v, want ErrOverflow", err)
	}
}

func TestCmpAndIsZero(t *testing.T) {
	a := mustParse(t, "1.00 USD")
	b := mustParse(t, "2.00 USD")

	for _, tt := range []struct {
		x, y Money
		want int
	}{{a, b, -1}, {b, a, 1}, {a, a, 0}} {
		got, err := tt.x.Cmp(tt.y)
		if err != nil {
			t.Fatalf("Cmp: %v", err)
		}
		if got != tt.want {
			t.Errorf("%s.Cmp(%s) = %d, want %d", tt.x, tt.y, got, tt.want)
		}
	}

	if !mustParse(t, "0.00 USD").IsZero() {
		t.Error("0.00 USD should be zero")
	}
	if a.IsZero() {
		t.Error("1.00 USD should not be zero")
	}
}

func TestNewRejectsBadCurrency(t *testing.T) {
	for _, c := range []Currency{"dollars", "ABC", "usd", "XXX", ""} {
		if _, err := NewMoney(1, c); !errors.Is(err, ErrInvalidCurrency) {
			t.Errorf("NewMoney(1, %q) error = %v, want ErrInvalidCurrency", c, err)
		}
	}
}

func TestParseCurrency(t *testing.T) {
	for _, c := range []string{"USD", "EUR", "IDR", "JPY", "GBP", "SGD", "AUD", "CHF", "XAU"} {
		if _, err := ParseCurrency(c); err != nil {
			t.Errorf("ParseCurrency(%q) = %v, want nil", c, err)
		}
	}
	for _, c := range []string{"ABC", "BTC", "ZZZ", "XXX", "XTS", "usd", "Usd", "US", "USDD", "", "U$D", "123"} {
		if _, err := ParseCurrency(c); !errors.Is(err, ErrInvalidCurrency) {
			t.Errorf("ParseCurrency(%q) = %v, want ErrInvalidCurrency", c, err)
		}
	}
}

func TestNeg(t *testing.T) {
	tests := map[string]string{
		"1.00 USD":     "-1.00 USD",
		"-1.00 USD":    "1.00 USD",
		"0.00 USD":     "0.00 USD",
		"0.000001 EUR": "-0.000001 EUR",
	}
	for in, want := range tests {
		t.Run(in, func(t *testing.T) {
			got, err := mustParse(t, in).Neg()
			if err != nil {
				t.Fatalf("Neg: %v", err)
			}
			if got.String() != want {
				t.Errorf("Neg(%s) = %s, want %s", in, got, want)
			}
		})
	}
}

func TestNegOverflow(t *testing.T) {
	min, err := NewMoney(math.MinInt64, "USD")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := min.Neg(); !errors.Is(err, ErrOverflow) {
		t.Errorf("Neg(min) error = %v, want ErrOverflow", err)
	}
}
