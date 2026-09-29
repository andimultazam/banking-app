package main

import (
	"strings"
	"testing"
	"time"

	"banking-app/internal/domain"
)

// session runs a script through the real wiring and returns everything printed.
func session(t *testing.T, script string) (string, int) {
	t.Helper()
	// Exercise the generated wiring, not a hand-rolled copy of it.
	service, err := initBank()
	if err != nil {
		t.Fatalf("initBank: %v", err)
	}

	var out strings.Builder
	code := run(service, strings.NewReader(script), &out)
	return out.String(), code
}

// The tier an account is opened on selects its fee schedule, resolved per
// withdrawal by the registry rather than fixed when the process started.
func TestSessionPricesByTier(t *testing.T) {
	tests := map[string]struct{ tier, want string }{
		"standard pays over the threshold": {"STANDARD", "alice: 399.00 USD"},
		"premium pays a flat fee":          {"PREMIUM", "alice: 399.00 USD"},
		"vip pays nothing":                 {"VIP", "alice: 400.00 USD"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			out, code := session(t, `
open alice USD `+tt.tier+`
deposit alice 1000.00 USD
withdraw alice 600.00 USD
`)
			if code != 0 {
				t.Fatalf("exit code = %d, want 0\n%s", code, out)
			}
			if !strings.Contains(out, tt.want) {
				t.Errorf("output missing %q:\n%s", tt.want, out)
			}
		})
	}
}

// A STANDARD withdrawal under the threshold is free; over it is not.
func TestSessionStandardTierThreshold(t *testing.T) {
	out, code := session(t, `
open alice USD
deposit alice 1000.00 USD
withdraw alice 500.00 USD
withdraw alice 500.00 USD
`)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\n%s", code, out)
	}
	// 1000 - 500 free, then 500 more with nothing left to pay a fee from is
	// still fine at exactly the threshold.
	for _, want := range []string{"alice: 500.00 USD", "alice: 0.00 USD"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestSessionRejectsUnknownTier(t *testing.T) {
	out, code := session(t, "open alice USD PLATINUM")
	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if !strings.Contains(out, "tier") {
		t.Errorf("output missing a tier error:\n%s", out)
	}
}

// The deployment's price list, priced against a chosen day rather than today's,
// so the test says the same thing every day of the week.
func TestDeploymentScheduleAddsWeekendSurcharge(t *testing.T) {
	registry, err := provideFeePolicies()
	if err != nil {
		t.Fatalf("provideFeePolicies: %v", err)
	}
	standard, err := registry.GetPolicy(domain.TierStandard)
	if err != nil {
		t.Fatalf("GetPolicy: %v", err)
	}

	amount, err := domain.ParseMoney("600.00 USD")
	if err != nil {
		t.Fatalf("ParseMoney: %v", err)
	}
	priceOn := func(day time.Time) string {
		fee, err := standard.CalculateFee(domain.TransactionContext{
			Type:    domain.TypeWithdrawal,
			Account: domain.Account{ID: "1000000", Owner: "alice", Currency: "USD", Type: domain.TypeCustomer, Tier: domain.TierStandard},
			Amount:  amount,
			Now:     day,
		})
		if err != nil {
			t.Fatalf("CalculateFee: %v", err)
		}
		return fee.String()
	}

	friday := time.Date(2026, 9, 18, 12, 0, 0, 0, time.UTC)
	saturday := friday.AddDate(0, 0, 1)
	sunday := friday.AddDate(0, 0, 2)
	monday := friday.AddDate(0, 0, 3)

	// Over the 500.00 threshold, so the tiered fee applies every day; the
	// surcharge is added on top at the weekend.
	for day, want := range map[time.Time]string{
		friday:   "1.00 USD",
		saturday: "3.00 USD",
		sunday:   "3.00 USD",
		monday:   "1.00 USD",
	} {
		if got := priceOn(day); got != want {
			t.Errorf("%s charged %s, want %s", day.Weekday(), got, want)
		}
	}

	// Under the threshold the tiered part is free, so the weekend costs only
	// the surcharge.
	amount, err = domain.ParseMoney("100.00 USD")
	if err != nil {
		t.Fatalf("ParseMoney: %v", err)
	}
	if got := priceOn(saturday); got != "2.00 USD" {
		t.Errorf("small weekend withdrawal charged %s, want 2.00 USD", got)
	}
	if got := priceOn(friday); got != "0.00 USD" {
		t.Errorf("small weekday withdrawal charged %s, want 0.00 USD", got)
	}
}
