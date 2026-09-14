package infrastructure

import (
	"fmt"
	"sync"

	"banking-app/internal/domain"
)

// InMemoryAccountRepo keeps accounts in memory. Safe for concurrent use.
//
// ponytail: one RWMutex over the whole map. Fine at this size; move to
// per-account locks or a real store if contention ever shows up in a profile.
type InMemoryAccountRepo struct {
	mu       sync.RWMutex
	accounts map[string]*domain.Account
}

func NewInMemoryAccountRepo() *InMemoryAccountRepo {
	return &InMemoryAccountRepo{accounts: make(map[string]*domain.Account)}
}

// Create stores a new account. It fails if the ID is already taken.
func (r *InMemoryAccountRepo) Create(acc domain.Account) error {
	if err := acc.Validate(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.accounts[acc.ID]; ok {
		return fmt.Errorf("%w: %s", domain.ErrAccountExists, acc.ID)
	}
	// acc is already this function's own copy of the caller's account.
	r.accounts[acc.ID] = &acc
	return nil
}

// Get returns a copy of the stored account by value, never the stored pointer:
// a caller holding *domain.Account could read and write it outside the lock,
// racing with Update.
func (r *InMemoryAccountRepo) Get(id string) (domain.Account, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	acc, ok := r.accounts[id]
	if !ok {
		return domain.Account{}, fmt.Errorf("%w: %s", domain.ErrAccountNotFound, id)
	}
	return *acc, nil
}

// Update applies mutate to the stored account while holding the write lock, so
// the read-modify-write is atomic. Taking a plain updated Account instead would
// let two concurrent balance changes overwrite each other.
//
// The account is only written back if mutate returns nil. mutate must not call
// back into the repo: the lock is not reentrant.
func (r *InMemoryAccountRepo) Update(id string, mutate func(*domain.Account) error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	stored, ok := r.accounts[id]
	if !ok {
		return fmt.Errorf("%w: %s", domain.ErrAccountNotFound, id)
	}
	// mutate works on a copy so a failed or rejected change leaves the stored
	// account untouched; it is committed only once every check has passed.
	acc := *stored
	if err := mutate(&acc); err != nil {
		return err
	}
	if acc.ID != id {
		return fmt.Errorf("%w: cannot change id %s to %s", domain.ErrInvalidAccount, id, acc.ID)
	}
	if err := acc.Validate(); err != nil {
		return err
	}
	*stored = acc
	return nil
}
