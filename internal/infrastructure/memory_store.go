package infrastructure

import (
	"fmt"
	"strconv"
	"sync"

	"banking-app/internal/domain"
)

// InMemoryLedgerStore implements both domain.AccountRepository and
// domain.TransactionRepository.
//
// They are separate interfaces because they serve separate aggregates, but one
// implementation, because posting a transaction has to read account balances
// and write the transaction under one lock. Two stores would mean two locks,
// and the choice between a lost overdraft guard and an ordering deadlock. A
// ledger already encompasses the accounts it posts against, so one type is an
// honest fit rather than a compromise.
//
// ponytail: one RWMutex over everything, and balances folded from scratch on
// every read. Fine at this size; a running balance or per-account locks are the
// upgrade when a profile says so.
type InMemoryLedgerStore struct {
	mu           sync.RWMutex
	accounts     map[string]domain.Account
	transactions map[string]domain.Transaction
	// accountTxIDs indexes transactions by the accounts
	accountTxIDs map[string][]string
	// nextAccount is the account number sequence. It starts high so that an
	// account number is never a small, guessable-looking integer and always has
	// the same shape.
	nextAccount uint64
}

// firstAccountID is where the account number sequence starts.
const firstAccountID = 1_000_000

func NewInMemoryLedgerStore() *InMemoryLedgerStore {
	return &InMemoryLedgerStore{
		accounts:     make(map[string]domain.Account),
		transactions: make(map[string]domain.Transaction),
		accountTxIDs: make(map[string][]string),
		nextAccount:  firstAccountID,
	}
}

// nextAccountIDLocked hands out the next account number. Numbers are never
// reused, and a gap is harmless: an allocated number that is never stored is
// the same nothing as a number never allocated. Callers hold the write lock.
func (r *InMemoryLedgerStore) nextAccountIDLocked() string {
	id := r.nextAccount
	r.nextAccount++
	return strconv.FormatUint(id, 10)
}

// CreateAccount stores the account, issuing its number, and returns it with
// that number filled in. An account that already carries one keeps it, so the
// bank's own accounts and anything restored from elsewhere still go in as they
// are.
func (r *InMemoryLedgerStore) CreateAccount(account domain.Account) (domain.Account, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if account.ID == "" {
		account.ID = r.nextAccountIDLocked()
	}
	if err := account.Validate(); err != nil {
		return domain.Account{}, err
	}
	if _, exists := r.accounts[account.ID]; exists {
		return domain.Account{}, fmt.Errorf("%w: %s", domain.ErrAccountExists, account.ID)
	}
	r.accounts[account.ID] = account
	return account, nil
}

func (r *InMemoryLedgerStore) GetAccount(id string) (domain.Account, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	account, ok := r.accounts[id]
	if !ok {
		return domain.Account{}, fmt.Errorf("%w: %s", domain.ErrAccountNotFound, id)
	}
	return account, nil
}

func (r *InMemoryLedgerStore) Balance(id string) (domain.Money, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.balanceLocked(id)
}

// Post records every leg of the transaction or none of them.
//
// The balances every leg lands on are read, and the resulting balances checked,
// under the same write lock that commits them. That is what stops two
// withdrawals from each seeing enough money and both going through.
func (r *InMemoryLedgerStore) PostTransaction(transaction domain.Transaction) error {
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

func (r *InMemoryLedgerStore) GetTransaction(id string) (domain.Transaction, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	transaction, ok := r.transactions[id]
	if !ok {
		return domain.Transaction{}, fmt.Errorf("%w: transaction %s not found", domain.ErrInvalidTransaction, id)
	}
	return transaction, nil
}

func (r *InMemoryLedgerStore) TransactionsFor(accountID string) ([]domain.Transaction, error) {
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
func (s *InMemoryLedgerStore) accountForLeg(leg domain.Leg, currency domain.Currency) (domain.Account, error) {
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
func (s *InMemoryLedgerStore) balanceLocked(id string) (domain.Money, error) {
	account, ok := s.accounts[id]
	if !ok {
		return domain.Money{}, fmt.Errorf("%w: %s", domain.ErrAccountNotFound, id)
	}
	balance, err := domain.NewMoney(0, account.Currency)
	if err != nil {
		return domain.Money{}, err
	}
	for _, transactionID := range s.accountTxIDs[id] {
		for _, leg := range s.transactions[transactionID].Legs {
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
