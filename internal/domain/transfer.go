package domain

import (
	"fmt"
	"time"
)

// TransferStatus is where a transfer has got to. An internal transfer is
// settled the moment it commits; the other states arrive with external
// transfers, which cannot be atomic because the other bank is not in our
// transaction.
type TransferStatus string

const TransferSettled TransferStatus = "settled"

// Transfer is the record of an intent to move money, separate from the entries
// that carry it out. Internal transfers barely need it, but an external one has
// a lifetime and an outcome, and that has to hang somewhere.
type Transfer struct {
	ID            string
	FromAccountID string
	ToAccountID   string
	Amount        Money
	Status        TransferStatus
	CreatedAt     time.Time
}

// AccountState is an account and its balance at one instant, as read under the
// repository's lock.
type AccountState struct {
	Account Account
	Balance Money
}

// NewTransfer builds a transfer and the ledger entries that carry it out: a
// debit on from and a matching credit on to, both stamped with the transfer's
// id so the pair can be recognised later.
//
// fromBalance must have been read under the same lock that will record the
// entries, or two transfers can each see enough money and both go through.
func NewTransfer(from, to Account, amount, fromBalance Money) (Transfer, []Entry, error) {
	if from.ID == to.ID {
		return Transfer{}, nil, fmt.Errorf("%w: cannot transfer to the same account %s", ErrInvalidTransfer, from.ID)
	}
	if from.Currency != to.Currency {
		return Transfer{}, nil, fmt.Errorf("%w: %s holds %s but %s holds %s, and converting between them is not supported",
			ErrCurrencyMismatch, from.ID, from.Currency, to.ID, to.Currency)
	}

	// The debit carries the overdraw rule, so it is the same Withdraw a
	// standalone withdrawal uses rather than a second copy of that check.
	debit, err := Withdraw(from.ID, amount, fromBalance)
	if err != nil {
		return Transfer{}, nil, err
	}
	credit, err := Deposit(to.ID, amount)
	if err != nil {
		return Transfer{}, nil, err
	}

	transfer := Transfer{
		ID:            randomID(),
		FromAccountID: from.ID,
		ToAccountID:   to.ID,
		Amount:        amount,
		Status:        TransferSettled,
		CreatedAt:     time.Now().UTC(),
	}
	debit.TransferID = transfer.ID
	credit.TransferID = transfer.ID
	return transfer, []Entry{debit, credit}, nil
}

// Validate reports whether the transfer is well-formed enough to record.
func (t Transfer) Validate() error {
	if t.ID == "" {
		return fmt.Errorf("%w: empty id", ErrInvalidTransfer)
	}
	if t.FromAccountID == "" || t.ToAccountID == "" {
		return fmt.Errorf("%w: transfer %s is missing an account", ErrInvalidTransfer, t.ID)
	}
	if t.FromAccountID == t.ToAccountID {
		return fmt.Errorf("%w: transfer %s has the same account on both sides", ErrInvalidTransfer, t.ID)
	}
	if t.Amount.Amount() <= 0 {
		return fmt.Errorf("%w: transfer %s moves %s", ErrInvalidAmount, t.ID, t.Amount)
	}
	if t.Status == "" {
		return fmt.Errorf("%w: transfer %s has no status", ErrInvalidTransfer, t.ID)
	}
	if t.CreatedAt.IsZero() {
		return fmt.Errorf("%w: transfer %s has no timestamp", ErrInvalidTransfer, t.ID)
	}
	return nil
}

// LegsSumToZero checks that a transfer's entries cancel out, which is what
// makes it a transfer: money moved, none created or destroyed. It counts a sum
// rather than a pair, so adding a fee leg later does not change this rule.
func LegsSumToZero(entries []Entry) error {
	if len(entries) < 2 {
		return fmt.Errorf("%w: a transfer needs at least two legs, got %d", ErrInvalidTransfer, len(entries))
	}
	sum, err := New(0, entries[0].Amount.Currency())
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if sum, err = sum.Add(entry.Amount); err != nil {
			return err
		}
	}
	if !sum.IsZero() {
		return fmt.Errorf("%w: legs do not cancel out, they net to %s", ErrInvalidTransfer, sum)
	}
	return nil
}
