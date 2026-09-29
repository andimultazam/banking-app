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
	r := StandardTierRegistry()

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
	p, err := StandardTierRegistry().GetPolicy(domain.TierStandard)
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
	if _, err := StandardTierRegistry().GetPolicy("PLATINUM"); err == nil {
		t.Error("expected an error for an unknown tier")
	}
	if _, err := StandardTierRegistry().GetPolicy(""); err == nil {
		t.Error("expected an error for an empty tier")
	}
}

// A deployment writes its own price list with the same builder.
func TestRegistryForTier(t *testing.T) {
	r := StandardTierRegistry().ForTier(domain.TierVIP, FlatFee{"USD": money(t, "0.25 USD")})

	standard, err := r.GetPolicy(domain.TierStandard)
	if err != nil {
		t.Fatalf("GetPolicy: %v", err)
	}
	if got := feeOf(t, standard, withdrawal(t, "10.00 USD")); got != "0.00 USD" {
		t.Errorf("STANDARD was disturbed: charged %s, want 0.00 USD", got)
	}

	p, err := r.GetPolicy(domain.TierVIP)
	if err != nil {
		t.Fatalf("GetPolicy: %v", err)
	}
	if got := feeOf(t, p, withdrawal(t, "10.00 USD")); got != "0.25 USD" {
		t.Errorf("VIP now pays %s, want 0.25 USD", got)
	}
}

// saturday and friday are fixed so a weekend rule can be tested without
// waiting for one.
var (
	saturday = time.Date(2026, 9, 19, 12, 0, 0, 0, time.UTC)
	friday   = time.Date(2026, 9, 18, 12, 0, 0, 0, time.UTC)
)

func withdrawalAt(t *testing.T, amount string, at time.Time) domain.TransactionContext {
	t.Helper()
	w := withdrawal(t, amount)
	w.Now = at
	return w
}

func TestCompositeFeeSumsItsParts(t *testing.T) {
	p := NewCompositeFeePolicy(
		FlatFee{"USD": money(t, "1.00 USD")},
		WeekendSurcharge{Fee: money(t, "0.50 USD")},
	)

	if got := feeOf(t, p, withdrawalAt(t, "10.00 USD", friday)); got != "1.00 USD" {
		t.Errorf("weekday fee = %s, want 1.00 USD", got)
	}
	if got := feeOf(t, p, withdrawalAt(t, "10.00 USD", saturday)); got != "1.50 USD" {
		t.Errorf("weekend fee = %s, want 1.50 USD", got)
	}
}

// A discount is a negative part, which is why it only means anything inside a
// composite.
func TestCompositeFeeAppliesDiscounts(t *testing.T) {
	promo := PromoDiscount{
		Discount: money(t, "0.40 USD"),
		From:     friday.Add(-24 * time.Hour),
		Until:    friday.Add(24 * time.Hour),
	}
	p := NewCompositeFeePolicy(FlatFee{"USD": money(t, "1.00 USD")}, promo)

	if got := feeOf(t, p, withdrawalAt(t, "10.00 USD", friday)); got != "0.60 USD" {
		t.Errorf("fee during the promotion = %s, want 0.60 USD", got)
	}
	// Outside the window the discount contributes nothing.
	if got := feeOf(t, p, withdrawalAt(t, "10.00 USD", friday.Add(48*time.Hour))); got != "1.00 USD" {
		t.Errorf("fee after the promotion = %s, want 1.00 USD", got)
	}
}

// However many promotions overlap, the bank never pays someone to withdraw.
func TestCompositeFeeNeverGoesNegative(t *testing.T) {
	generous := func(amount string) PromoDiscount {
		return PromoDiscount{
			Discount: money(t, amount),
			From:     friday.Add(-time.Hour),
			Until:    friday.Add(time.Hour),
		}
	}
	p := NewCompositeFeePolicy(
		FlatFee{"USD": money(t, "1.00 USD")},
		generous("0.80 USD"),
		generous("0.80 USD"),
	)

	if got := feeOf(t, p, withdrawalAt(t, "10.00 USD", friday)); got != "0.00 USD" {
		t.Errorf("fee = %s, want 0.00 USD: a fee must never be a payment", got)
	}
}

// The parts are handed the same transaction and answer independently, so
// listing them differently cannot change the price.
func TestCompositeFeeIsOrderIndependent(t *testing.T) {
	base := FlatFee{"USD": money(t, "1.00 USD")}
	surcharge := WeekendSurcharge{Fee: money(t, "0.50 USD")}
	promo := PromoDiscount{
		Discount: money(t, "0.25 USD"),
		From:     saturday.Add(-time.Hour),
		Until:    saturday.Add(time.Hour),
	}
	ctx := withdrawalAt(t, "10.00 USD", saturday)

	forwards := feeOf(t, NewCompositeFeePolicy(base, surcharge, promo), ctx)
	backwards := feeOf(t, NewCompositeFeePolicy(promo, surcharge, base), ctx)
	if forwards != backwards {
		t.Errorf("order changed the price: %s then %s", forwards, backwards)
	}
	if forwards != "1.25 USD" {
		t.Errorf("fee = %s, want 1.25 USD", forwards)
	}
}

func TestCompositeFeeWithNoParts(t *testing.T) {
	if got := feeOf(t, NewCompositeFeePolicy(), withdrawal(t, "10.00 USD")); got != "0.00 USD" {
		t.Errorf("empty composite charged %s, want 0.00 USD", got)
	}
}

// A composite is a policy, so it goes wherever one goes, including inside a
// registry entry or inside another composite.
func TestCompositeFeeNests(t *testing.T) {
	inner := NewCompositeFeePolicy(FlatFee{"USD": money(t, "0.30 USD")}, FlatFee{"USD": money(t, "0.20 USD")})
	outer := NewCompositeFeePolicy(inner, FlatFee{"USD": money(t, "1.00 USD")})

	if got := feeOf(t, outer, withdrawal(t, "10.00 USD")); got != "1.50 USD" {
		t.Errorf("nested composite charged %s, want 1.50 USD", got)
	}

	registry := StandardTierRegistry().ForTier(domain.TierPremium, outer)
	p, err := registry.GetPolicy(domain.TierPremium)
	if err != nil {
		t.Fatalf("GetPolicy: %v", err)
	}
	if got := feeOf(t, p, withdrawal(t, "10.00 USD")); got != "1.50 USD" {
		t.Errorf("composite behind the registry charged %s, want 1.50 USD", got)
	}
}

func TestWeekendSurcharge(t *testing.T) {
	p := WeekendSurcharge{Fee: money(t, "0.50 USD")}
	for day, want := range map[time.Time]string{
		friday:                       "0.00 USD",
		saturday:                     "0.50 USD",
		saturday.Add(24 * time.Hour): "0.50 USD", // sunday
		saturday.Add(48 * time.Hour): "0.00 USD", // monday
	} {
		if got := feeOf(t, p, withdrawalAt(t, "10.00 USD", day)); got != want {
			t.Errorf("%s charged %s, want %s", day.Weekday(), got, want)
		}
	}
}

// A part priced in another currency contributes nothing rather than poisoning
// the sum with a currency the transaction is not in.
func TestPartsInAnotherCurrencyAreIgnored(t *testing.T) {
	p := NewCompositeFeePolicy(
		FlatFee{"USD": money(t, "1.00 USD")},
		WeekendSurcharge{Fee: money(t, "5.00 EUR")},
	)
	if got := feeOf(t, p, withdrawalAt(t, "10.00 USD", saturday)); got != "1.00 USD" {
		t.Errorf("fee = %s, want 1.00 USD", got)
	}
}

// Several policies on one tier are charged together.
func TestForTierComposesSeveralPolicies(t *testing.T) {
	r := NewTierRegistry().ForTier(
		domain.TierStandard,
		FlatFee{"USD": money(t, "1.00 USD")},
		WeekendSurcharge{Fee: money(t, "0.50 USD")},
	)
	p, err := r.GetPolicy(domain.TierStandard)
	if err != nil {
		t.Fatalf("GetPolicy: %v", err)
	}
	if got := feeOf(t, p, withdrawalAt(t, "10.00 USD", friday)); got != "1.00 USD" {
		t.Errorf("weekday fee = %s, want 1.00 USD", got)
	}
	if got := feeOf(t, p, withdrawalAt(t, "10.00 USD", saturday)); got != "1.50 USD" {
		t.Errorf("weekend fee = %s, want 1.50 USD", got)
	}
}

// A tier named with no policies is free, and one named with a single policy is
// not wrapped in a composite it does not need.
func TestForTierWithNoneOrOnePolicy(t *testing.T) {
	free, err := NewTierRegistry().ForTier(domain.TierVIP).GetPolicy(domain.TierVIP)
	if err != nil {
		t.Fatalf("GetPolicy: %v", err)
	}
	if got := feeOf(t, free, withdrawal(t, "10.00 USD")); got != "0.00 USD" {
		t.Errorf("a tier with no policies charged %s, want 0.00 USD", got)
	}

	only := FlatFee{"USD": money(t, "1.00 USD")}
	single, err := NewTierRegistry().ForTier(domain.TierPremium, only).GetPolicy(domain.TierPremium)
	if err != nil {
		t.Fatalf("GetPolicy: %v", err)
	}
	if _, wrapped := single.(*CompositeFeePolicy); wrapped {
		t.Error("a single policy was wrapped in a composite")
	}
}

// A tier the registry was never told about is refused, so an incomplete price
// list cannot quietly give money away.
func TestRegistryRefusesUndeclaredTier(t *testing.T) {
	r := NewTierRegistry().ForTier(domain.TierVIP, ZeroFee{})
	if _, err := r.GetPolicy(domain.TierStandard); err == nil {
		t.Error("an undeclared tier was priced instead of refused")
	}
}

// Every link returns a new registry, so a schedule already handed out cannot be
// re-priced by whoever still holds an earlier one.
func TestForTierDoesNotMutateItsReceiver(t *testing.T) {
	base := StandardTierRegistry()
	expensive := base.ForTier(domain.TierVIP, FlatFee{"USD": money(t, "9.99 USD")})

	original, err := base.GetPolicy(domain.TierVIP)
	if err != nil {
		t.Fatalf("GetPolicy: %v", err)
	}
	if got := feeOf(t, original, withdrawal(t, "10.00 USD")); got != "0.00 USD" {
		t.Errorf("the original registry was re-priced: VIP now pays %s", got)
	}
	changed, _ := expensive.GetPolicy(domain.TierVIP)
	if got := feeOf(t, changed, withdrawal(t, "10.00 USD")); got != "9.99 USD" {
		t.Errorf("the new registry charges %s, want 9.99 USD", got)
	}
}
