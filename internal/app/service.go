package app

import (
	"banking-app/internal/domain"
)

// AccountRepository persists accounts. Declared here, in the package that
// consumes it, so app never has to import the package that implements it.
type AccountRepository interface {
	Create(account domain.Account) error
	Get(id string) (domain.Account, error)
	Update(id string, mutate func(*domain.Account) error) error
}

// AccountFactory builds new accounts, including their IDs.
type AccountFactory interface {
	New(owner string, opening domain.Money) (domain.Account, error)
}

// BankingService is the application-level entry point for account operations.
type BankingService struct {
	accountRepo    AccountRepository
	accountFactory AccountFactory
}

func NewBankingService(accountRepo AccountRepository, accountFactory AccountFactory) *BankingService {
	return &BankingService{accountRepo: accountRepo, accountFactory: accountFactory}
}

// CreateAccount opens a new account for owner with the given starting balance
// and returns it. The ID is assigned by the factory.
func (s *BankingService) CreateAccount(owner string, opening domain.Money) (domain.Account, error) {
	account, err := s.accountFactory.New(owner, opening)
	if err != nil {
		return domain.Account{}, err
	}
	if err := s.accountRepo.Create(account); err != nil {
		return domain.Account{}, err
	}
	return account, nil
}
