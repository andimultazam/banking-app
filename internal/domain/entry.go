package domain

import (
	"fmt"
	"time"
)

// Entry is one immutable movement of money on an account. Entries are never
// updated or deleted; a mistake is corrected by appending its reversal. The
// account's balance is the sum of its entries, not a field anyone assigns.
//
// Amount is signed: positive credits the account, negative debits it.
type Entry struct {
	ID         string
	AccountID  string
	Amount     Money
	TransferID string
	CreatedAt  time.Time
}

// NewEntry builds a ledger entry. Zero is allowed here because an account may
// be opened with no money in it; the rules about direction and size belong to
// the operation, so Deposit is the one that insists on a positive amount.
//
// ponytail: the ID and clock are taken straight from the process. Inject them
// if a test ever needs to pin an entry's time or ID.
func NewEntry(accountID string, amount Money) (Entry, error) {
	entry := Entry{
		ID:        randomID(),
		AccountID: accountID,
		Amount:    amount,
		CreatedAt: time.Now().UTC(),
	}
	if err := entry.Validate(); err != nil {
		return Entry{}, err
	}
	return entry, nil
}

// Deposit builds an entry that credits the account. The amount must be
// positive: a deposit that removes money is a withdrawal, spelled out as one.
func Deposit(accountID string, amount Money) (Entry, error) {
	if amount.Amount() <= 0 {
		return Entry{}, fmt.Errorf("%w: deposit must be positive, got %s", ErrInvalidAmount, amount)
	}
	return NewEntry(accountID, amount)
}

// Validate reports whether the entry is well-formed enough to record.
func (e Entry) Validate() error {
	if e.ID == "" {
		return fmt.Errorf("%w: empty id", ErrInvalidEntry)
	}
	if e.AccountID == "" {
		return fmt.Errorf("%w: empty account id", ErrInvalidEntry)
	}
	// The zero Money carries no currency and would sum with nothing.
	if _, err := ParseCurrency(string(e.Amount.Currency())); err != nil {
		return fmt.Errorf("%w: entry %s: %w", ErrInvalidEntry, e.ID, err)
	}
	if e.CreatedAt.IsZero() {
		return fmt.Errorf("%w: entry %s has no timestamp", ErrInvalidEntry, e.ID)
	}
	return nil
}

// Withdraw builds an entry that debits the account. amount is the positive sum
// to take out; the entry records it as a negative, because the ledger only
// stores signed movements.
//
// balance is the balance the withdrawal will apply to, and the withdrawal is
// refused if it would leave that balance below zero. The caller must read that
// balance under the same lock that records the entry, or two withdrawals can
// each see enough money and both succeed. Repository.Append exists to make
// that hard to get wrong.
func Withdraw(accountID string, amount, balance Money) (Entry, error) {
	if amount.Amount() <= 0 {
		return Entry{}, fmt.Errorf("%w: withdrawal must be positive, got %s", ErrInvalidAmount, amount)
	}
	debit, err := amount.Neg()
	if err != nil {
		return Entry{}, err
	}
	remaining, err := balance.Add(debit)
	if err != nil {
		return Entry{}, err
	}
	if remaining.Amount() < 0 {
		return Entry{}, fmt.Errorf("%w: balance is %s, cannot withdraw %s", ErrInsufficientFunds, balance, amount)
	}
	return NewEntry(accountID, debit)
}
