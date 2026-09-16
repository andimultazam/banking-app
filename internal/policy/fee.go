// Package policy holds the bank's configurable rules, the things that change by
// product or by regulator rather than by correctness. The interfaces these
// satisfy are declared by the package that consumes them.
//
// Every policy here is a pure function of the transaction it is handed. None of
// them reads a repository, so pricing never runs a query of its own.
package policy

import (
	"fmt"

	"banking-app/internal/domain"
)

// ZeroFee charges nothing.
type ZeroFee struct{}

func (ZeroFee) CalculateFee(c domain.TransactionContext) (domain.Money, error) {
	return domain.New(0, c.Amount.Currency())
}

// FlatFee charges a fixed amount, set per currency. A currency with no entry is
// charged nothing, so an unconfigured currency costs the bank revenue rather
// than overcharging a customer.
type FlatFee map[domain.Currency]domain.Money

func (f FlatFee) CalculateFee(c domain.TransactionContext) (domain.Money, error) {
	if fee, ok := f[c.Amount.Currency()]; ok {
		return fee, nil
	}
	return domain.New(0, c.Amount.Currency())
}

// Tier is a fee that applies while the amount is no larger than UpTo.
type Tier struct {
	UpTo domain.Money
	Fee  domain.Money
}

// TieredFee charges by size: the fee of the first tier the amount fits inside,
// or FeeAbove for anything larger than every tier. Tiers are checked in order,
// so they should be listed smallest first.
type TieredFee struct {
	Tiers    []Tier
	FeeAbove domain.Money
}

func (t TieredFee) CalculateFee(c domain.TransactionContext) (domain.Money, error) {
	for _, tier := range t.Tiers {
		fits, err := c.Amount.Cmp(tier.UpTo)
		if err != nil {
			return domain.Money{}, fmt.Errorf("pricing tier %s: %w", tier.UpTo, err)
		}
		if fits <= 0 {
			return tier.Fee, nil
		}
	}
	if t.FeeAbove.Currency() != c.Amount.Currency() {
		return domain.New(0, c.Amount.Currency())
	}
	return t.FeeAbove, nil
}

// DefaultFeePolicyRegistry resolves a fee policy from an account's tier.
//
// Selecting by tier is separate from what a policy then looks at: the registry
// answers which policy, the context answers what it sees.
type DefaultFeePolicyRegistry struct {
	policies map[domain.AccountTier]domain.FeePolicy
}

// NewFeePolicyRegistry returns the bank's standard schedule.
func NewFeePolicyRegistry() *DefaultFeePolicyRegistry {
	return &DefaultFeePolicyRegistry{
		policies: map[domain.AccountTier]domain.FeePolicy{
			// Small withdrawals are free; large ones are not.
			domain.TierStandard: TieredFee{
				Tiers:    []Tier{{UpTo: mustMoney("500.00 USD"), Fee: mustMoney("0.00 USD")}},
				FeeAbove: mustMoney("1.00 USD"),
			},
			domain.TierPremium: FlatFee{"USD": mustMoney("1.00 USD")},
			domain.TierVIP:     ZeroFee{},
		},
	}
}

// GetPolicy returns the policy for a tier. An unknown tier is an error rather
// than a silent fallback: guessing what to charge is worse than refusing.
func (r *DefaultFeePolicyRegistry) GetPolicy(tier domain.AccountTier) (domain.FeePolicy, error) {
	p, exists := r.policies[tier]
	if !exists {
		return nil, fmt.Errorf("%w: unknown account tier %q", domain.ErrInvalidAccount, tier)
	}
	return p, nil
}

// Set replaces the policy for a tier, so a deployment can price differently
// without a new registry type.
func (r *DefaultFeePolicyRegistry) Set(tier domain.AccountTier, p domain.FeePolicy) {
	r.policies[tier] = p
}

// mustMoney is for the constants in this file, which are known good at compile
// time. Anything from outside goes through domain.ParseMoney and its error.
func mustMoney(s string) domain.Money {
	m, err := domain.ParseMoney(s)
	if err != nil {
		panic("policy: bad constant " + s + ": " + err.Error())
	}
	return m
}
