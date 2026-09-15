package app

import (
	"fmt"

	"banking-app/internal/domain"
)

// FeePolicy decides what the bank charges
type FeePolicy interface {
	WithdrawalFee(amount domain.Money) (domain.Money, error)
}

// BankingService orchestrates the ledger. It holds no rules of its own: it
// assembles the legs of a transaction and hands them to the ledger, which
// refuses anything that does not balance or that an account cannot hold.
type BankingService struct {
	accountRepo     domain.AccountRepository
	transactionRepo domain.TransactionRepository
	feePolicy       FeePolicy
}

func NewBankingService(
	accountRepo domain.AccountRepository,
	transactionRepo domain.TransactionRepository,
	feePolicy FeePolicy,
) *BankingService {
	return &BankingService{accountRepo: accountRepo, transactionRepo: transactionRepo, feePolicy: feePolicy}
}

// requireCustomerAccount refuses a system account id supplied by a caller.
//
// System accounts are the bank's own books. They move only as a consequence of
// a customer operation, never as a party the customer names: a transfer out of
// the customer-deposits account balances perfectly and mints money from
// nothing, so no ledger invariant will catch it. This is the control that does.
func requireCustomerAccount(accountID string) error {
	if domain.IsSystemAccountID(accountID) {
		return fmt.Errorf("%w: %s is not a customer account", domain.ErrInvalidAccount, accountID)
	}
	return nil
}

// OpenAccount opens an empty customer account. Money arrives through a deposit
// like any other movement, so there is no opening balance to record here.
func (s *BankingService) OpenAccount(owner, currency string) (domain.Account, error) {
	parsed, err := domain.ParseCurrency(currency)
	if err != nil {
		return domain.Account{}, err
	}
	account, err := domain.NewAccount(owner, parsed)
	if err != nil {
		return domain.Account{}, err
	}
	if err := s.accountRepo.Create(account); err != nil {
		return domain.Account{}, err
	}
	return account, nil
}

// Deposit posts a two-leg balanced transaction:
// +amount to the customer account, -amount from the bank's cash account.
func (s *BankingService) Deposit(accountID, amount, currency string) error {
	if err := requireCustomerAccount(accountID); err != nil {
		return err
	}
	credit, err := domain.ParseMoney(amount + " " + currency)
	if err != nil {
		return err
	}
	if credit.Amount() <= 0 {
		return fmt.Errorf("%w: deposit must be positive, got %s", domain.ErrInvalidAmount, credit)
	}
	debit, err := credit.Neg()
	if err != nil {
		return err
	}

	legs := []domain.Leg{
		{AccountID: accountID, Amount: credit},
		{AccountID: domain.SystemAccountID(domain.SystemCustomerDeposits, credit.Currency()), Amount: debit},
	}

	transaction, err := domain.NewTransaction(domain.NewID(), domain.TypeDeposit, legs)
	if err != nil {
		return err
	}
	return s.transactionRepo.Post(transaction)
}

// Withdraw applies the fee policy and posts a two- or three-leg balanced
// transaction: -(amount + fee) from the customer account, +amount to the bank's
// cash account, +fee to fee revenue.
func (s *BankingService) Withdraw(accountID, amount, currency string) error {
	if err := requireCustomerAccount(accountID); err != nil {
		return err
	}
	requested, err := domain.ParseMoney(amount + " " + currency)
	if err != nil {
		return err
	}
	if requested.Amount() <= 0 {
		return fmt.Errorf("%w: withdrawal must be positive, got %s", domain.ErrInvalidAmount, requested)
	}

	fee, err := s.feePolicy.WithdrawalFee(requested)
	if err != nil {
		return err
	}
	if fee.Amount() < 0 {
		return fmt.Errorf("%w: fee policy returned %s", domain.ErrInvalidAmount, fee)
	}
	totalDebit, err := requested.Add(fee)
	if err != nil {
		return err
	}
	debit, err := totalDebit.Neg()
	if err != nil {
		return err
	}

	legs := []domain.Leg{
		{AccountID: accountID, Amount: debit},
		{AccountID: domain.SystemAccountID(domain.SystemCustomerDeposits, requested.Currency()), Amount: requested},
	}
	if fee.Amount() > 0 {
		legs = append(legs, domain.Leg{
			AccountID: domain.SystemAccountID(domain.SystemFeeRevenue, fee.Currency()),
			Amount:    fee,
		})
	}

	transaction, err := domain.NewTransaction(domain.NewID(), domain.TypeWithdrawal, legs)
	if err != nil {
		return err
	}
	return s.transactionRepo.Post(transaction)
}

// Transfer posts a two-leg transaction moving money directly between accounts:
// -amount from the sender, +amount to the recipient.
//
// Both accounts must hold the same currency. Converting between currencies is a
// separate step that this does not do.
func (s *BankingService) Transfer(fromID, toID, amount, currency string) error {
	for _, accountID := range []string{fromID, toID} {
		if err := requireCustomerAccount(accountID); err != nil {
			return err
		}
	}
	if fromID == toID {
		return fmt.Errorf("%w: cannot transfer to the same account %s", domain.ErrInvalidTransaction, fromID)
	}
	credit, err := domain.ParseMoney(amount + " " + currency)
	if err != nil {
		return err
	}
	if credit.Amount() <= 0 {
		return fmt.Errorf("%w: transfer must be positive, got %s", domain.ErrInvalidAmount, credit)
	}
	debit, err := credit.Neg()
	if err != nil {
		return err
	}

	legs := []domain.Leg{
		{AccountID: fromID, Amount: debit},
		{AccountID: toID, Amount: credit},
	}

	transaction, err := domain.NewTransaction(domain.NewID(), domain.TypeTransfer, legs)
	if err != nil {
		return err
	}
	return s.transactionRepo.Post(transaction)
}

// Balance returns what the account's legs add up to.
func (s *BankingService) Balance(accountID string) (domain.Money, error) {
	return s.accountRepo.Balance(accountID)
}

// History returns every transaction touching the account, oldest first.
func (s *BankingService) History(accountID string) ([]domain.Transaction, error) {
	return s.transactionRepo.ForAccount(accountID)
}
