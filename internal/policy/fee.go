// Package policy holds the bank's configurable rules, the things that change by
// product or by regulator rather than by correctness. The interface these
// satisfy is declared by the package that consumes them.
package policy

import "banking-app/internal/domain"

// NoFee charges nothing.
type NoFee struct{}

func (NoFee) WithdrawalFee(amount domain.Money) (domain.Money, error) {
	return domain.New(0, amount.Currency())
}

// FlatFee charges a fixed amount per withdrawal, set per currency. A currency
// with no entry is charged nothing, so an unconfigured currency costs the bank
// revenue rather than overcharging a customer.
type FlatFee map[domain.Currency]domain.Money

func (f FlatFee) WithdrawalFee(amount domain.Money) (domain.Money, error) {
	if fee, ok := f[amount.Currency()]; ok {
		return fee, nil
	}
	return domain.New(0, amount.Currency())
}
