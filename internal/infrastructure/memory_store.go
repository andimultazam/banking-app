package infrastructure

import (
	"fmt"
	"sync"

	"banking-app/internal/domain"
)

// ledgerStore is the state the two repositories share.
//
// They are separate types because they serve separate aggregates, but they
// cannot be separate stores: posting a transaction has to read account
// balances and write the transaction under one lock, or the balance check it
// makes is worth nothing. Two stores would mean two locks, and the choice
// between a lost overdraft guard and an ordering deadlock.
type ledgerStore struct {
	mu           sync.RWMutex
	accounts     map[string]domain.Account
	transactions map[string]domain.Transaction
	// accountTxIDs indexes transactions by the accounts
	accountTxIDs map[string][]string
}

// InMemoryAccountRepo stores accounts.
type InMemoryAccountRepo struct{ *ledgerStore }

// InMemoryTransactionRepo stores posted transactions.
type InMemoryTransactionRepo struct{ *ledgerStore }

// NewInMemoryLedger returns the two repositories over one store, so that a
// transaction touching accounts and the ledger still commits atomically.
func NewInMemoryLedger() (*InMemoryAccountRepo, *InMemoryTransactionRepo) {
	store := &ledgerStore{
		accounts:     make(map[string]domain.Account),
		transactions: make(map[string]domain.Transaction),
		accountTxIDs: make(map[string][]string),
	}
	return &InMemoryAccountRepo{store}, &InMemoryTransactionRepo{store}
}

func (r *InMemoryAccountRepo) Create(account domain.Account) error {
	if err := account.Validate(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.accounts[account.ID]; exists {
		return fmt.Errorf("%w: %s", domain.ErrAccountExists, account.ID)
	}
	r.accounts[account.ID] = account
	return nil
}

func (r *InMemoryAccountRepo) Get(id string) (domain.Account, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	account, ok := r.accounts[id]
	if !ok {
		return domain.Account{}, fmt.Errorf("%w: %s", domain.ErrAccountNotFound, id)
	}
	return account, nil
}

func (r *InMemoryAccountRepo) Balance(id string) (domain.Money, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.balanceLocked(id)
}

// Post records every leg of the transaction or none of them.
//
// The balances every leg lands on are read, and the resulting balances checked,
// under the same write lock that commits them. That is what stops two
// withdrawals from each seeing enough money and both going through.
func (r *InMemoryTransactionRepo) Post(transaction domain.Transaction) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, posted := r.transactions[transaction.ID]; posted {
		return fmt.Errorf("%w: transaction %s is already posted", domain.ErrInvalidTransaction, transaction.ID)
	}

	// Work out where every touched account would end up before writing
	// anything, so a transaction that any account cannot absorb writes nothing.
	resulting := make(map[string]domain.Money, len(transaction.Legs))
	for _, leg := range transaction.Legs {
		account, err := r.accountForLeg(leg, transaction.Currency())
		if err != nil {
			return err
		}
		balance, seen := resulting[leg.AccountID]
		if !seen {
			if balance, err = r.balanceLocked(leg.AccountID); err != nil {
				return err
			}
		}
		if balance, err = balance.Add(leg.Amount); err != nil {
			return err
		}
		// The account says what balances it may stand at; this only enforces it.
		if err := account.CanHold(balance); err != nil {
			return err
		}
		resulting[leg.AccountID] = balance
	}

	r.transactions[transaction.ID] = transaction
	for accountID := range resulting {
		r.accountTxIDs[accountID] = append(r.accountTxIDs[accountID], transaction.ID)
	}
	return nil
}

func (r *InMemoryTransactionRepo) Get(id string) (domain.Transaction, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	transaction, ok := r.transactions[id]
	if !ok {
		return domain.Transaction{}, fmt.Errorf("%w: transaction %s not found", domain.ErrInvalidTransaction, id)
	}
	return transaction, nil
}

func (r *InMemoryTransactionRepo) ForAccount(accountID string) ([]domain.Transaction, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if _, ok := r.accounts[accountID]; !ok {
		return nil, fmt.Errorf("%w: %s", domain.ErrAccountNotFound, accountID)
	}
	ids := r.accountTxIDs[accountID]
	history := make([]domain.Transaction, 0, len(ids))
	for _, id := range ids {
		history = append(history, r.transactions[id])
	}
	return history, nil
}

// accountForLeg returns the account a leg posts against, opening the bank's own
// accounts on first use so that no bootstrap step has to remember to. A missing
// customer account is still an error: a typo must not quietly become a ledger.
func (s *ledgerStore) accountForLeg(leg domain.Leg, currency domain.Currency) (domain.Account, error) {
	account, ok := s.accounts[leg.AccountID]
	if !ok {
		if !domain.IsSystemAccountID(leg.AccountID) {
			return domain.Account{}, fmt.Errorf("%w: %s", domain.ErrAccountNotFound, leg.AccountID)
		}
		opened, err := domain.NewSystemAccount(leg.AccountID, currency)
		if err != nil {
			return domain.Account{}, err
		}
		s.accounts[opened.ID] = opened
		return opened, nil
	}
	if account.Currency != leg.Amount.Currency() {
		return domain.Account{}, fmt.Errorf("%w: account %s holds %s, leg is %s",
			domain.ErrCurrencyMismatch, account.ID, account.Currency, leg.Amount.Currency())
	}
	return account, nil
}

// balanceLocked folds every leg posted against the account. Callers hold the lock.
func (s *ledgerStore) balanceLocked(id string) (domain.Money, error) {
	account, ok := s.accounts[id]
	if !ok {
		return domain.Money{}, fmt.Errorf("%w: %s", domain.ErrAccountNotFound, id)
	}
	balance, err := domain.New(0, account.Currency)
	if err != nil {
		return domain.Money{}, err
	}
	for _, id := range s.accountTxIDs[id] {
		for _, leg := range s.transactions[id].Legs {
			if leg.AccountID != id {
				continue
			}
			if balance, err = balance.Add(leg.Amount); err != nil {
				return domain.Money{}, err
			}
		}
	}
	return balance, nil
}
