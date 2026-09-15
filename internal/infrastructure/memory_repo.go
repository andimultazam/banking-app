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
	mu        sync.RWMutex
	accounts  map[string]*domain.Account
	ledgers   map[string][]domain.Entry
	transfers map[string]domain.Transfer
}

func NewInMemoryAccountRepo() *InMemoryAccountRepo {
	return &InMemoryAccountRepo{
		accounts:  make(map[string]*domain.Account),
		ledgers:   make(map[string][]domain.Entry),
		transfers: make(map[string]domain.Transfer),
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

// Transfer records a transfer and all of its entries in one go: either every
// leg lands or none does. build is handed both accounts with their balances, so
// a rule that depends on them (the sender not overdrawing) is decided under the
// same write lock that commits the entries.
func (r *InMemoryAccountRepo) Transfer(fromID, toID string, build func(from, to domain.AccountState) (domain.Transfer, []domain.Entry, error)) (domain.Transfer, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	from, err := r.accountState(fromID)
	if err != nil {
		return domain.Transfer{}, err
	}
	to, err := r.accountState(toID)
	if err != nil {
		return domain.Transfer{}, err
	}

	transfer, entries, err := build(from, to)
	if err != nil {
		return domain.Transfer{}, err
	}
	if err := transfer.Validate(); err != nil {
		return domain.Transfer{}, err
	}
	if _, taken := r.transfers[transfer.ID]; taken {
		return domain.Transfer{}, fmt.Errorf("%w: transfer %s already recorded", domain.ErrInvalidTransfer, transfer.ID)
	}
	// Money must only move, never appear or vanish.
	if err := domain.LegsSumToZero(entries); err != nil {
		return domain.Transfer{}, err
	}

	// Walk the legs against running balances first, so nothing is written
	// unless every one of them is acceptable.
	balances := map[string]domain.Money{fromID: from.Balance, toID: to.Balance}
	for _, entry := range entries {
		if err := entry.Validate(); err != nil {
			return domain.Transfer{}, err
		}
		if entry.TransferID != transfer.ID {
			return domain.Transfer{}, fmt.Errorf("%w: entry %s is stamped with transfer %s, not %s",
				domain.ErrInvalidEntry, entry.ID, entry.TransferID, transfer.ID)
		}
		balance, ok := balances[entry.AccountID]
		if !ok {
			return domain.Transfer{}, fmt.Errorf("%w: entry %s is for account %s, which is not part of this transfer",
				domain.ErrInvalidEntry, entry.ID, entry.AccountID)
		}
		if balances[entry.AccountID], err = balance.Add(entry.Amount); err != nil {
			return domain.Transfer{}, err
		}
	}

	for _, entry := range entries {
		r.ledgers[entry.AccountID] = append(r.ledgers[entry.AccountID], entry)
	}
	r.transfers[transfer.ID] = transfer
	return transfer, nil
}

// GetTransfer returns a recorded transfer.
func (r *InMemoryAccountRepo) GetTransfer(id string) (domain.Transfer, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	transfer, ok := r.transfers[id]
	if !ok {
		return domain.Transfer{}, fmt.Errorf("%w: transfer %s", domain.ErrInvalidTransfer, id)
	}
	return transfer, nil
}

// accountState reads an account and its balance. Callers must hold the lock.
func (r *InMemoryAccountRepo) accountState(accountID string) (domain.AccountState, error) {
	account, ok := r.accounts[accountID]
	if !ok {
		return domain.AccountState{}, fmt.Errorf("%w: %s", domain.ErrAccountNotFound, accountID)
	}
	balance, err := r.balanceLock(accountID)
	if err != nil {
		return domain.AccountState{}, err
	}
	return domain.AccountState{Account: *account, Balance: balance}, nil
}
