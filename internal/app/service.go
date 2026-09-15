package app

import (
	"banking-app/internal/domain"
)

// AccountRepository stores accounts and their append-only ledgers. Declared
// here, in the package that consumes it, so app never has to import the
// package that implements it.
type AccountRepository interface {
	Create(account domain.Account, opening domain.Entry) error
	Get(id string) (domain.Account, error)
	Balance(id string) (domain.Money, error)
	Entries(id string) ([]domain.Entry, error)
	Append(id string, build func(balance domain.Money) (domain.Entry, error)) (domain.Entry, error)
	Transfer(fromID, toID string, build func(from, to domain.AccountState) (domain.Transfer, []domain.Entry, error)) (domain.Transfer, error)
	GetTransfer(id string) (domain.Transfer, error)
}

// AccountFactory builds new accounts, including their IDs, together with the
// opening entry of the ledger.
type AccountFactory interface {
	New(owner string, opening domain.Money) (domain.Account, domain.Entry, error)
}

// BankingService is the application-level entry point for account operations.
type BankingService struct {
	accountRepo    AccountRepository
	accountFactory AccountFactory
}

func NewBankingService(accountRepo AccountRepository, accountFactory AccountFactory) *BankingService {
	return &BankingService{accountRepo: accountRepo, accountFactory: accountFactory}
}

// OpenAccount opens a new account for owner and records the opening entry that
// puts the starting money in it. The ID is assigned by the factory.
func (s *BankingService) OpenAccount(owner string, opening domain.Money) (domain.Account, error) {
	account, openingEntry, err := s.accountFactory.New(owner, opening)
	if err != nil {
		return domain.Account{}, err
	}
	if err := s.accountRepo.Create(account, openingEntry); err != nil {
		return domain.Account{}, err
	}
	return account, nil
}

// Deposit records a credit on the account's ledger and returns the new entry.
//
// amount is a decimal string such as "50.00" and currency its ISO 4217 code,
// the two halves of Money's own text form, so ParseMoney does the validating.
func (s *BankingService) Deposit(id, amount, currency string) (domain.Entry, error) {
	credit, err := domain.ParseMoney(amount + " " + currency)
	if err != nil {
		return domain.Entry{}, err
	}
	// a deposit is an append entry to the ledger, it is not vulnerable to concurrent deposit
	return s.accountRepo.Append(id, func(domain.Money) (domain.Entry, error) {
		return domain.Deposit(id, credit)
	})
}

// Balance returns the account's balance: the sum of its ledger.
func (s *BankingService) Balance(id string) (domain.Money, error) {
	return s.accountRepo.Balance(id)
}

// History returns the account's entries, oldest first.
func (s *BankingService) History(id string) ([]domain.Entry, error) {
	return s.accountRepo.Entries(id)
}

// Withdraw records a debit on the account's ledger and returns the new entry.
// It is refused if it would overdraw the account.
//
// The balance is read and the entry recorded under one lock inside Append, so
// two withdrawals cannot both see the same money and both take it.
func (s *BankingService) Withdraw(id, amount, currency string) (domain.Entry, error) {
	debit, err := domain.ParseMoney(amount + " " + currency)
	if err != nil {
		return domain.Entry{}, err
	}
	return s.accountRepo.Append(id, func(balance domain.Money) (domain.Entry, error) {
		return domain.Withdraw(id, debit, balance)
	})
}

// Transfer moves money between two accounts of this bank, recording a debit on
// one ledger and a matching credit on the other. Both land or neither does.
//
// Both accounts must hold the same currency
func (s *BankingService) Transfer(fromID, toID, amount, currency string) (domain.Transfer, error) {
	moving, err := domain.ParseMoney(amount + " " + currency)
	if err != nil {
		return domain.Transfer{}, err
	}
	return s.accountRepo.Transfer(fromID, toID, func(from, to domain.AccountState) (domain.Transfer, []domain.Entry, error) {
		return domain.NewTransfer(from.Account, to.Account, moving, from.Balance)
	})
}

// GetTransfer returns a recorded transfer.
func (s *BankingService) GetTransfer(id string) (domain.Transfer, error) {
	return s.accountRepo.GetTransfer(id)
}
