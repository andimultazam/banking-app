package infrastructure

import (
	"fmt"
	"slices"
	"sync"

	"banking-app/internal/domain"
)

// InMemoryAccountRepo keeps accounts and their ledgers in memory. Safe for
// concurrent use.
//
// ponytail: one RWMutex over everything. Fine at this size; move to per-account
// locks or a real store if contention ever shows up in a profile.
type InMemoryAccountRepo struct {
	mu       sync.RWMutex
	accounts map[string]*domain.Account
	ledgers  map[string][]domain.Entry
}

func NewInMemoryAccountRepo() *InMemoryAccountRepo {
	return &InMemoryAccountRepo{
		accounts: make(map[string]*domain.Account),
		ledgers:  make(map[string][]domain.Entry),
	}
}

// Create records a new account and the opening entry of its ledger together.
// Either both land or neither does: an account whose history does not explain
// its balance is worse than no account.
func (r *InMemoryAccountRepo) Create(account domain.Account, opening domain.Entry) error {
	if err := account.Validate(); err != nil {
		return err
	}
	if err := opening.Validate(); err != nil {
		return err
	}
	if opening.AccountID != account.ID {
		return fmt.Errorf("%w: opening entry belongs to account %s, not %s",
			domain.ErrInvalidEntry, opening.AccountID, account.ID)
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.accounts[account.ID]; ok {
		return fmt.Errorf("%w: %s", domain.ErrAccountExists, account.ID)
	}
	// account is already this function's own copy of the caller's account.
	r.accounts[account.ID] = &account
	r.ledgers[account.ID] = []domain.Entry{opening}
	return nil
}

// Get returns a copy of the stored account by value, never the stored pointer:
// a caller holding *domain.Account could read and write it outside the lock.
func (r *InMemoryAccountRepo) Get(id string) (domain.Account, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	account, ok := r.accounts[id]
	if !ok {
		return domain.Account{}, fmt.Errorf("%w: %s", domain.ErrAccountNotFound, id)
	}
	return *account, nil
}

// Balance sums the account's ledger.
func (r *InMemoryAccountRepo) Balance(accountID string) (domain.Money, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.balanceLock(accountID)
}

// Entries returns the account's history, oldest first.
func (r *InMemoryAccountRepo) Entries(accountID string) ([]domain.Entry, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if _, ok := r.accounts[accountID]; !ok {
		return nil, fmt.Errorf("%w: %s", domain.ErrAccountNotFound, accountID)
	}
	// Clone so a caller appending to the result cannot reach the stored slice.
	return slices.Clone(r.ledgers[accountID]), nil
}

// Append records one entry. build is handed the balance as it stands and
// returns the entry to record, so a rule that depends on the current balance
// (a withdrawal not overdrawing it) is decided under the same write lock that
// commits the entry. Nothing is recorded if build returns an error
func (r *InMemoryAccountRepo) Append(accountID string, build func(balance domain.Money) (domain.Entry, error)) (domain.Entry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	balance, err := r.balanceLock(accountID)
	if err != nil {
		return domain.Entry{}, err
	}
	entry, err := build(balance)
	if err != nil {
		return domain.Entry{}, err
	}
	if err := entry.Validate(); err != nil {
		return domain.Entry{}, err
	}
	if entry.AccountID != accountID {
		return domain.Entry{}, fmt.Errorf("%w: entry %s belongs to account %s, not %s",
			domain.ErrInvalidEntry, entry.ID, entry.AccountID, accountID)
	}
	// Reject an entry the balance cannot absorb (foreign currency, overflow)
	// before it reaches the ledger, where it would poison every later read.
	if _, err := balance.Add(entry.Amount); err != nil {
		return domain.Entry{}, err
	}

	r.ledgers[accountID] = append(r.ledgers[accountID], entry)
	return entry, nil
}

// balanceLock folds the ledger. Callers must already hold the lock.
func (r *InMemoryAccountRepo) balanceLock(accountID string) (domain.Money, error) {
	account, ok := r.accounts[accountID]
	if !ok {
		return domain.Money{}, fmt.Errorf("%w: %s", domain.ErrAccountNotFound, accountID)
	}
	return account.Balance(r.ledgers[accountID])
}
