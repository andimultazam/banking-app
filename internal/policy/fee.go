// Package policy holds the bank's configurable rules, the things that change by
// product or by regulator rather than by correctness. The interfaces these
// satisfy are declared by the package that consumes them.
//
// Every policy here is a pure function of the transaction it is handed. None of
// them reads a repository, so pricing never runs a query of its own.
package policy

import (
	"fmt"
	"maps"
	"time"

	"banking-app/internal/domain"
)

// ZeroFee charges nothing.
type ZeroFee struct{}

func (ZeroFee) CalculateFee(c domain.TransactionContext) (domain.Money, error) {
	return domain.NewMoney(0, c.Amount.Currency())
}

// FlatFee charges a fixed amount, set per currency. A currency with no entry is
// charged nothing, so an unconfigured currency costs the bank revenue rather
// than overcharging a customer.
type FlatFee map[domain.Currency]domain.Money

func (f FlatFee) CalculateFee(c domain.TransactionContext) (domain.Money, error) {
	if fee, ok := f[c.Amount.Currency()]; ok {
		return fee, nil
	}
	return domain.NewMoney(0, c.Amount.Currency())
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
		return domain.NewMoney(0, c.Amount.Currency())
	}
	return t.FeeAbove, nil
}

// TierRegistry resolves a fee policy from an account's tier.
//
// Selecting by tier is separate from what a policy then looks at: the registry
// answers which policy, the context answers what it sees.
//
// It is built by chaining ForTier, and every link returns a new registry, so
// the one handed to the service can never be re-priced afterwards by whoever
// still holds an earlier link.
type TierRegistry struct {
	policies map[domain.AccountTier]domain.FeePolicy
}

// NewTierRegistry starts an empty price list. A tier it is never told about is
// an error at pricing time rather than a silent zero, so an incomplete
// schedule cannot quietly give money away.
func NewTierRegistry() *TierRegistry {
	return &TierRegistry{policies: make(map[domain.AccountTier]domain.FeePolicy)}
}

// ForTier prices a tier with the given policies, charged together: several are
// composed into one sum, one is used as it is, and none means the tier is free.
//
// The receiver is left alone; the new registry is the return value.
func (r *TierRegistry) ForTier(tier domain.AccountTier, policies ...domain.FeePolicy) *TierRegistry {
	// A copy, not the receiver's own map: a registry already handed to the
	// service is read on every withdrawal with no lock, so nothing that can
	// still reach it may write to it.
	next := &TierRegistry{policies: make(map[domain.AccountTier]domain.FeePolicy, len(r.policies)+1)}
	maps.Copy(next.policies, r.policies)

	switch len(policies) {
	case 0:
		next.policies[tier] = ZeroFee{}
	case 1:
		next.policies[tier] = policies[0]
	default:
		next.policies[tier] = NewCompositeFeePolicy(policies...)
	}
	return next
}

// GetPolicy returns the policy for a tier. An unknown tier is an error rather
// than a silent fallback: guessing what to charge is worse than refusing.
func (r *TierRegistry) GetPolicy(tier domain.AccountTier) (domain.FeePolicy, error) {
	p, exists := r.policies[tier]
	if !exists {
		return nil, fmt.Errorf("%w: unknown account tier %q", domain.ErrInvalidAccount, tier)
	}
	return p, nil
}

// StandardTierRegistry is the bank's default price list, written in the same
// form a deployment would write its own.
func StandardTierRegistry() *TierRegistry {
	return NewTierRegistry().
		ForTier(domain.TierStandard, StandardWithdrawalFee()).
		ForTier(domain.TierPremium, FlatFee{"USD": mustMoney("1.00 USD")}).
		ForTier(domain.TierVIP, ZeroFee{})
}

// StandardWithdrawalFee is what a STANDARD account pays on a withdrawal before
// any surcharge: nothing up to 500.00, then 1.00.
//
// Exported so a deployment adding a surcharge can keep this part rather than
// restating the thresholds, since ForTier replaces a tier's policies rather
// than adding to them.
func StandardWithdrawalFee() TieredFee {
	return TieredFee{
		Tiers:    []Tier{{UpTo: mustMoney("500.00 USD"), Fee: mustMoney("0.00 USD")}},
		FeeAbove: mustMoney("1.00 USD"),
	}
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

// CompositeFeePolicy charges the sum of several policies, so a price is built
// from independent parts: a base fee, a surcharge, a discount.
//
// Each part is handed the same transaction and answers on its own, so the sum
// does not depend on the order they are listed in. A part that needs to see the
// running total is a different shape and would need the total passed to it.
//
// A part may return a negative amount, which is how a discount is expressed,
// but the total is floored at zero: the bank does not pay a customer to
// withdraw, however many promotions happen to overlap.
type CompositeFeePolicy struct {
	policies []domain.FeePolicy
}

// NewCompositeFeePolicy composes any number of policies. With none, it charges
// nothing.
func NewCompositeFeePolicy(policies ...domain.FeePolicy) *CompositeFeePolicy {
	return &CompositeFeePolicy{policies: policies}
}

func (c *CompositeFeePolicy) CalculateFee(ctx domain.TransactionContext) (domain.Money, error) {
	total, err := domain.NewMoney(0, ctx.Amount.Currency())
	if err != nil {
		return domain.Money{}, err
	}
	for _, p := range c.policies {
		part, err := p.CalculateFee(ctx)
		if err != nil {
			return domain.Money{}, err
		}
		// Money.Add rejects a part priced in another currency and refuses to
		// wrap on overflow, so neither can pass silently into a charge.
		if total, err = total.Add(part); err != nil {
			return domain.Money{}, err
		}
	}
	if total.Amount() < 0 {
		return domain.NewMoney(0, ctx.Amount.Currency())
	}
	return total, nil
}

// WeekendSurcharge adds a fee on Saturdays and Sundays. It reads the clock from
// the transaction rather than the process, so a test can pick the day.
type WeekendSurcharge struct {
	Fee domain.Money
}

func (w WeekendSurcharge) CalculateFee(ctx domain.TransactionContext) (domain.Money, error) {
	weekend := ctx.Now.Weekday() == time.Saturday || ctx.Now.Weekday() == time.Sunday
	if !weekend || w.Fee.Currency() != ctx.Amount.Currency() {
		return domain.NewMoney(0, ctx.Amount.Currency())
	}
	return w.Fee, nil
}

// PromoDiscount takes a fixed amount off the fee while a promotion runs. It
// returns a negative amount, which only makes sense inside a composite: alone
// it would be a policy that pays people.
//
// The window is half open, [From, Until), so promotions can be listed back to
// back without overlapping by a nanosecond.
type PromoDiscount struct {
	Discount domain.Money
	From     time.Time
	Until    time.Time
}

func (p PromoDiscount) CalculateFee(ctx domain.TransactionContext) (domain.Money, error) {
	running := !ctx.Now.Before(p.From) && ctx.Now.Before(p.Until)
	if !running || p.Discount.Currency() != ctx.Amount.Currency() {
		return domain.NewMoney(0, ctx.Amount.Currency())
	}
	return p.Discount.Neg()
}
