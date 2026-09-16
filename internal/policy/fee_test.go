package policy

import (
	"testing"
	"time"

	"banking-app/internal/domain"
)

func money(t *testing.T, s string) domain.Money {
	t.Helper()
	m, err := domain.ParseMoney(s)
	if err != nil {
		t.Fatalf("ParseMoney(%q): %v", s, err)
	}
	return m
}

var now = time.Date(2026, 9, 16, 12, 0, 0, 0, time.UTC)

// withdrawal builds a context for a withdrawal of the given amount.
func withdrawal(t *testing.T, amount string) domain.TransactionContext {
	t.Helper()
	return domain.TransactionContext{
		Type:    domain.TypeWithdrawal,
		Account: domain.Account{ID: "acc-1", Owner: "alice", Currency: "USD", Type: domain.TypeCustomer, Tier: domain.TierStandard},
		Amount:  money(t, amount),
		Now:     now,
	}
}

func feeOf(t *testing.T, p domain.FeePolicy, w domain.TransactionContext) string {
	t.Helper()
	fee, err := p.CalculateFee(w)
	if err != nil {
		t.Fatalf("CalculateFee: %v", err)
	}
	return fee.String()
}

func TestZeroFee(t *testing.T) {
	if got := feeOf(t, ZeroFee{}, withdrawal(t, "100.00 USD")); got != "0.00 USD" {
		t.Errorf("fee = %s, want 0.00 USD", got)
	}
}

func TestFlatFee(t *testing.T) {
	p := FlatFee{"USD": money(t, "0.50 USD")}
	if got := feeOf(t, p, withdrawal(t, "100.00 USD")); got != "0.50 USD" {
		t.Errorf("fee = %s, want 0.50 USD", got)
	}
	// A currency with no configured fee is charged nothing, in its own currency.
	idr := withdrawal(t, "100.00 USD")
	idr.Account.Currency = "IDR"
	idr.Amount = money(t, "100.00 IDR")
	if got := feeOf(t, p, idr); got != "0.00 IDR" {
		t.Errorf("fee = %s, want 0.00 IDR", got)
	}
}
func TestRegistryResolvesByTier(t *testing.T) {
	r := NewFeePolicyRegistry()

	tests := map[domain.AccountTier]struct{ amount, want string }{
		// STANDARD pays nothing on small withdrawals and 1.00 over the threshold.
		domain.TierStandard: {"100.00 USD", "0.00 USD"},
		domain.TierPremium:  {"100.00 USD", "1.00 USD"},
		domain.TierVIP:      {"100.00 USD", "0.00 USD"},
	}
	for tier, tt := range tests {
		t.Run(string(tier), func(t *testing.T) {
			p, err := r.GetPolicy(tier)
			if err != nil {
				t.Fatalf("GetPolicy(%s): %v", tier, err)
			}
			w := withdrawal(t, tt.amount)
			w.Account.Tier = tier
			if got := feeOf(t, p, w); got != tt.want {
				t.Errorf("%s pays %s on %s, want %s", tier, got, tt.amount, tt.want)
			}
		})
	}
}

func TestRegistryStandardTierChargesLargeWithdrawals(t *testing.T) {
	p, err := NewFeePolicyRegistry().GetPolicy(domain.TierStandard)
	if err != nil {
		t.Fatalf("GetPolicy: %v", err)
	}
	for amount, want := range map[string]string{
		"500.00 USD": "0.00 USD",
		"500.01 USD": "1.00 USD",
	} {
		if got := feeOf(t, p, withdrawal(t, amount)); got != want {
			t.Errorf("fee on %s = %s, want %s", amount, got, want)
		}
	}
}

// An unknown tier is refused rather than quietly charged nothing: guessing
// what to charge is worse than declining to.
func TestRegistryRejectsUnknownTier(t *testing.T) {
	if _, err := NewFeePolicyRegistry().GetPolicy("PLATINUM"); err == nil {
		t.Error("expected an error for an unknown tier")
	}
	if _, err := NewFeePolicyRegistry().GetPolicy(""); err == nil {
		t.Error("expected an error for an empty tier")
	}
}

// A deployment can price differently without a new registry type.
func TestRegistrySet(t *testing.T) {
	r := NewFeePolicyRegistry()
	r.Set(domain.TierVIP, FlatFee{"USD": money(t, "0.25 USD")})

	p, err := r.GetPolicy(domain.TierVIP)
	if err != nil {
		t.Fatalf("GetPolicy: %v", err)
	}
	if got := feeOf(t, p, withdrawal(t, "10.00 USD")); got != "0.25 USD" {
		t.Errorf("VIP now pays %s, want 0.25 USD", got)
	}
}
