package domain

import (
	"errors"
	"fmt"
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
