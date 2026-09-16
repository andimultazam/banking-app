package domain

import "time"

// AccountTier is what the bank charges a customer as. It selects a fee policy,
// so it is the account's, not the transaction's.
type AccountTier string

const (
	TierStandard AccountTier = "STANDARD"
	TierPremium  AccountTier = "PREMIUM"
	TierVIP      AccountTier = "VIP"
)

// FeePolicy decides what the bank charges for one transaction.
//
// It lives here rather than in the package that consumes it because both the
// service and the registry that resolves policies have to name the same type:
// a registry returning its own FeePolicy would not satisfy a service expecting
// another, since Go interfaces are not covariant in their return types.
type FeePolicy interface {
	CalculateFee(c TransactionContext) (Money, error)
}

// TransactionContext is everything a fee policy may look at. It is plain data
// on purpose: a policy stays a pure function of what it is handed, so it never
// reaches for a repository and can be tested without one.
type TransactionContext struct {
	Type    TransactionType
	Account Account
	Amount  Money
	Now     time.Time
}

// Tier is the account's tier, the key a registry resolves a policy by.
func (c TransactionContext) Tier() AccountTier { return c.Account.Tier }
