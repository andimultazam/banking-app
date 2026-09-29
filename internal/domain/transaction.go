package domain

import (
	"fmt"
	"time"

	"github.com/google/uuid"
)

// TransactionRepository stores transactions. Post is the whole write surface
// of the ledger: every movement of money is one transaction, so there is
// exactly one operation an implementation has to make atomic.
type TransactionRepository interface {
	// PostTransaction records every leg or none of them, refusing the
	// transaction if any account it touches could not hold the resulting
	// balance.
	PostTransaction(transaction Transaction) error
	GetTransaction(id string) (Transaction, error)
	// TransactionsFor returns every transaction with a leg on the account,
	// oldest first.
	TransactionsFor(accountID string) ([]Transaction, error)
}

// TransactionType says what a transaction was for. It is stored rather than
// inferred from the legs, because once fees and system accounts exist the legs
// alone no longer tell you.
type TransactionType string

const (
	TypeDeposit    TransactionType = "DEPOSIT"
	TypeWithdrawal TransactionType = "WITHDRAWAL"
	TypeTransfer   TransactionType = "TRANSFER"
)

// Leg is one account's share of a transaction. Amount is signed: positive
// credits the account, negative debits it.
//
// A leg carries no timestamp of its own. Every leg of a transaction happened at
// the same instant by definition, so the time belongs to the transaction.
type Leg struct {
	ID        string
	AccountID string
	Amount    Money
}

// Transaction is one atomic movement of money and the only thing the ledger
// ever writes. Its legs are recorded together or not at all, which is what
// makes the transaction the consistency boundary rather than the account.
//
// The legs always sum to zero: money moves between accounts, and it is never
// created or destroyed. Money entering or leaving the bank moves against a
// system account, so that holds for deposits and withdrawals too.
type Transaction struct {
	ID        string
	Type      TransactionType
	Legs      []Leg
	CreatedAt time.Time
}

// NewID returns a UUIDv7: a 48-bit millisecond timestamp followed by random
// bits, so ids are unguessable but still sort into creation order.
func NewID() string { return uuid.Must(uuid.NewV7()).String() }

// NewTransaction validates and builds a transaction. It refuses anything whose
// legs do not cancel out, so an unbalanced Transaction cannot be held at all.
func NewTransaction(id string, kind TransactionType, legs []Leg) (Transaction, error) {
	if id == "" {
		return Transaction{}, fmt.Errorf("%w: empty id", ErrInvalidTransaction)
	}
	if kind == "" {
		return Transaction{}, fmt.Errorf("%w: transaction %s has no kind", ErrInvalidTransaction, id)
	}
	if len(legs) < 2 {
		return Transaction{}, fmt.Errorf("%w: transaction %s has %d legs, a balanced transaction needs at least two",
			ErrInvalidTransaction, id, len(legs))
	}

	built := make([]Leg, 0, len(legs))
	sum, err := NewMoney(0, legs[0].Amount.Currency())
	if err != nil {
		return Transaction{}, fmt.Errorf("%w: transaction %s: %w", ErrInvalidTransaction, id, err)
	}
	for _, leg := range legs {
		if leg.AccountID == "" {
			return Transaction{}, fmt.Errorf("%w: transaction %s has a leg with no account", ErrInvalidTransaction, id)
		}
		if leg.Amount.IsZero() {
			return Transaction{}, fmt.Errorf("%w: transaction %s has a leg on %s that moves nothing",
				ErrInvalidAmount, id, leg.AccountID)
		}
		// Add rejects a leg in another currency, which is what stops a
		// transaction from straddling two of them.
		if sum, err = sum.Add(leg.Amount); err != nil {
			return Transaction{}, err
		}
		if leg.ID == "" {
			leg.ID = NewID()
		}
		built = append(built, leg)
	}
	if !sum.IsZero() {
		return Transaction{}, fmt.Errorf("%w: transaction %s does not balance, its legs net to %s",
			ErrInvalidTransaction, id, sum)
	}

	return Transaction{ID: id, Type: kind, Legs: built, CreatedAt: time.Now().UTC()}, nil
}

// Currency returns the single currency every leg is denominated in.
func (t Transaction) Currency() Currency { return t.Legs[0].Amount.Currency() }

// LegFor returns the leg belonging to accountID, if the transaction has one.
func (t Transaction) LegFor(accountID string) (Leg, bool) {
	for _, leg := range t.Legs {
		if leg.AccountID == accountID {
			return leg, true
		}
	}
	return Leg{}, false
}
