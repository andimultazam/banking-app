package domain

import (
	"errors"
	"fmt"

	"github.com/google/uuid"
)

var (
	ErrAccountNotFound = errors.New("account not found")
	ErrAccountExists   = errors.New("account already exists")
	ErrInvalidAccount  = errors.New("invalid account")
)

// Account is a single balance held by an owner.
type Account struct {
	ID      string
	Owner   string
	Balance Money
}

// Validate reports whether the account is well-formed enough to store.
func (a Account) Validate() error {
	if a.ID == "" {
		return fmt.Errorf("%w: empty id", ErrInvalidAccount)
	}
	if a.Owner == "" {
		return fmt.Errorf("%w: empty owner", ErrInvalidAccount)
	}
	// The zero Money carries no currency and would combine with nothing.
	if _, err := ParseCurrency(string(a.Balance.Currency())); err != nil {
		return fmt.Errorf("%w: account %s: %w", ErrInvalidAccount, a.ID, err)
	}
	return nil
}

// AccountFactory builds new accounts, owning ID generation so callers never
// mint an ID themselves. The zero value is usable and produces random IDs;
// tests set NewID to get deterministic ones.
type AccountFactory struct {
	NewID func() string
}

// New builds a valid account with a freshly generated ID. The opening
// balance may not be negative: an account is not born overdrawn.
func (f AccountFactory) New(owner string, opening Money) (Account, error) {
	newID := f.NewID
	if newID == nil {
		newID = randomID
	}
	a := Account{ID: newID(), Owner: owner, Balance: opening}
	if err := a.Validate(); err != nil {
		return Account{}, err
	}
	if a.Balance.Amount() < 0 {
		return Account{}, fmt.Errorf("%w: negative opening balance %s", ErrInvalidAccount, opening)
	}
	return a, nil
}

// randomID returns a UUIDv7: a 48-bit millisecond timestamp followed by random
// bits, so IDs are unguessable but still sort into creation order, in the
// string form too. NewV7 only fails if the system CSPRNG does, which is not a
// condition this process can carry on through.
func randomID() string { return uuid.Must(uuid.NewV7()).String() }
