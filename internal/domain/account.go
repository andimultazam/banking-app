package domain

import (
	"errors"
	"fmt"

	"github.com/google/uuid"
)

var (
	ErrAccountNotFound   = errors.New("account not found")
	ErrAccountExists     = errors.New("account already exists")
	ErrInvalidAccount    = errors.New("invalid account")
	ErrInvalidAmount     = errors.New("invalid amount")
	ErrInvalidEntry      = errors.New("invalid entry")
	ErrInsufficientFunds = errors.New("insufficient funds")
	ErrInvalidTransfer   = errors.New("invalid transfer")
)

// Account identifies a ledger and the currency it is denominated in. It holds
// no balance: the balance is the sum of the account's entries, so there is no
// stored number that can drift out of step with the history.
type Account struct {
	ID       string
	Owner    string
	Currency Currency
}

// Validate reports whether the account is well-formed enough to store.
func (a Account) Validate() error {
	if a.ID == "" {
		return fmt.Errorf("%w: empty id", ErrInvalidAccount)
	}
	if a.Owner == "" {
		return fmt.Errorf("%w: empty owner", ErrInvalidAccount)
	}
	if _, err := ParseCurrency(string(a.Currency)); err != nil {
		return fmt.Errorf("%w: account %s: %w", ErrInvalidAccount, a.ID, err)
	}
	return nil
}

// Balance folds the entries onto a zero balance in the account's currency.
// Money.Add does the work of rejecting a foreign currency or an overflow.
//
// ponytail: O(n) over the whole history every time. Fine while histories are
// short; cache a running balance or snapshot periodically when they are not.
func (a Account) Balance(entries []Entry) (Money, error) {
	balance, err := New(0, a.Currency)
	if err != nil {
		return Money{}, err
	}
	for _, entry := range entries {
		if entry.AccountID != a.ID {
			return Money{}, fmt.Errorf("%w: entry %s belongs to account %s, not %s",
				ErrInvalidEntry, entry.ID, entry.AccountID, a.ID)
		}
		if balance, err = balance.Add(entry.Amount); err != nil {
			return Money{}, err
		}
	}
	return balance, nil
}

// AccountFactory builds new accounts, owning ID generation so callers never
// mint an ID themselves. The zero value is usable and produces random IDs;
// tests set NewID to get deterministic ones.
type AccountFactory struct {
	NewID func() string
}

// New builds a valid account together with the opening entry that puts the
// starting money in it. The two are returned as a pair because an account and
// the first line of its ledger have to be recorded together or not at all.
//
// The opening balance may be zero, since an account can be opened empty, but
// not negative: an account is not born overdrawn
func (f AccountFactory) New(owner string, opening Money) (Account, Entry, error) {
	newID := f.NewID
	if newID == nil {
		newID = randomID
	}
	account := Account{ID: newID(), Owner: owner, Currency: opening.Currency()}
	if err := account.Validate(); err != nil {
		return Account{}, Entry{}, err
	}
	if opening.Amount() < 0 {
		return Account{}, Entry{}, fmt.Errorf("%w: negative opening balance %s", ErrInvalidAccount, opening)
	}
	entry, err := NewEntry(account.ID, opening)
	if err != nil {
		return Account{}, Entry{}, err
	}
	return account, entry, nil
}

// randomID returns a UUIDv7: a 48-bit millisecond timestamp followed by random
// bits, so IDs are unguessable but still sort into creation order, in the
// string form too. NewV7 only fails if the system CSPRNG does, which is not a
// condition this process can carry on through.
func randomID() string { return uuid.Must(uuid.NewV7()).String() }
