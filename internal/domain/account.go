package domain

import (
	"errors"
	"fmt"
	"strings"
)

var (
	ErrAccountNotFound    = errors.New("account not found")
	ErrAccountExists      = errors.New("account already exists")
	ErrInvalidAccount     = errors.New("invalid account")
	ErrInvalidAmount      = errors.New("invalid amount")
	ErrInvalidTransaction = errors.New("invalid transaction")
	ErrInsufficientFunds  = errors.New("insufficient funds")
)

type AccountRepository interface {
	Create(account Account) error
	Get(id string) (Account, error)
	Balance(id string) (Money, error)
}

// AccountType separates a customer's money from the bank's own position
type AccountType string

const (
	TypeCustomer AccountType = "CUSTOMER"
	TypeSystem   AccountType = "SYSTEM"
)

// System accounts give money somewhere to come from and go to, so that every
// transaction balances even when it crosses the edge of the bank.
const (
	// SystemCustomerDeposits is what the bank owes its customers. It is the
	// mirror of every customer balance added up, so it sits negative while
	// anyone holds money: a deposit grows the obligation, a withdrawal shrinks it
	SystemCustomerDeposits = "SYSTEM_CUSTOMER_DEPOSITS"
	SystemFeeRevenue       = "SYSTEM_FEE_REVENUE"
	systemPrefix           = "SYSTEM_"
)

// SystemAccountID qualifies a system account with a currency, because an
// account holds exactly one and the bank deals in several.
func SystemAccountID(base string, currency Currency) string {
	return base + ":" + string(currency)
}

// IsSystemAccountID reports whether an id names a system account.
func IsSystemAccountID(id string) bool { return strings.HasPrefix(id, systemPrefix) }

// Account identifies a ledger and the currency it is denominated in. It holds
// no balance: the balance is the sum of the legs posted against it, so there is
// no stored number that can drift out of step with the history.
type Account struct {
	ID       string
	Owner    string
	Currency Currency
	Type     AccountType
}

// NewAccount opens a customer account. It starts empty: money arrives through
// a transaction like any other movement, never as a field set at creation.
func NewAccount(owner string, currency Currency) (Account, error) {
	account := Account{ID: NewID(), Owner: owner, Currency: currency, Type: TypeCustomer}
	if err := account.Validate(); err != nil {
		return Account{}, err
	}
	return account, nil
}

// NewSystemAccount opens one of the bank's own accounts.
func NewSystemAccount(id string, currency Currency) (Account, error) {
	if !IsSystemAccountID(id) {
		return Account{}, fmt.Errorf("%w: %s is not a system account id", ErrInvalidAccount, id)
	}
	account := Account{ID: id, Owner: "bank", Currency: currency, Type: TypeSystem}
	if err := account.Validate(); err != nil {
		return Account{}, err
	}
	return account, nil
}

// Validate reports whether the account is well-formed enough to store.
func (a Account) Validate() error {
	if a.ID == "" {
		return fmt.Errorf("%w: empty id", ErrInvalidAccount)
	}
	if a.Owner == "" {
		return fmt.Errorf("%w: empty owner", ErrInvalidAccount)
	}
	if a.Type != TypeCustomer && a.Type != TypeSystem {
		return fmt.Errorf("%w: account %s has type %q", ErrInvalidAccount, a.ID, a.Type)
	}
	// The id and the type have to agree
	if IsSystemAccountID(a.ID) != (a.Type == TypeSystem) {
		return fmt.Errorf("%w: account %s is type %s but its id says otherwise",
			ErrInvalidAccount, a.ID, a.Type)
	}
	if _, err := ParseCurrency(string(a.Currency)); err != nil {
		return fmt.Errorf("%w: account %s: %w", ErrInvalidAccount, a.ID, err)
	}
	return nil
}

// CanHold reports whether the account is allowed to stand at this balance. A
// customer account may not go negative; a system account is the bank's own
// position and is expected to, since every deposit pushes its cash account down.
func (a Account) CanHold(balance Money) error {
	if a.Type == TypeSystem {
		return nil
	}
	if balance.Amount() < 0 {
		return fmt.Errorf("%w: account %s would stand at %s", ErrInsufficientFunds, a.ID, balance)
	}
	return nil
}
