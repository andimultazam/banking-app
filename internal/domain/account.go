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
	// CreateAccount stores the account and returns it with its number filled
	// in. Numbers come from the store, the way a database sequence does, so a
	// caller opening an account neither supplies one nor asks for one.
	CreateAccount(account Account) (Account, error)
	GetAccount(id string) (Account, error)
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
	// Tier selects which fee policy prices this account's transactions.
	Tier AccountTier
}

// NewAccount describes a customer account to open. It carries no number: the
// store issues one when it records the account. It also starts empty, because
// money arrives through a transaction like any other movement, never as a field
// set at creation.
func NewAccount(owner string, currency Currency, tier AccountTier) (Account, error) {
	account := Account{Owner: owner, Currency: currency, Type: TypeCustomer, Tier: tier}
	if err := account.validateDetails(); err != nil {
		return Account{}, err
	}
	return account, nil
}

// NewSystemAccount opens one of the bank's own accounts.
func NewSystemAccount(id string, currency Currency) (Account, error) {
	if !IsSystemAccountID(id) {
		return Account{}, fmt.Errorf("%w: %s is not a system account id", ErrInvalidAccount, id)
	}
	account := Account{ID: id, Owner: "bank", Currency: currency, Type: TypeSystem, Tier: TierStandard}
	if err := account.Validate(); err != nil {
		return Account{}, err
	}
	return account, nil
}

// Validate reports whether the account is well-formed enough to store. An
// account still waiting for its number fails here by design: only the store
// issues numbers, so only the store can hand back a storable account.
func (a Account) Validate() error {
	if a.ID == "" {
		return fmt.Errorf("%w: empty id", ErrInvalidAccount)
	}

	if IsSystemAccountID(a.ID) != (a.Type == TypeSystem) {
		return fmt.Errorf("%w: account %s is type %s but its id says otherwise",
			ErrInvalidAccount, a.ID, a.Type)
	}
	return a.validateDetails()
}

// validateDetails checks everything that does not depend on the account having
// been issued a number yet.
func (a Account) validateDetails() error {
	if a.Owner == "" {
		return fmt.Errorf("%w: empty owner", ErrInvalidAccount)
	}
	if a.Type != TypeCustomer && a.Type != TypeSystem {
		return fmt.Errorf("%w: account %s has type %q", ErrInvalidAccount, a.ID, a.Type)
	}
	if _, err := ParseCurrency(string(a.Currency)); err != nil {
		return fmt.Errorf("%w: account %s: %w", ErrInvalidAccount, a.ID, err)
	}
	switch a.Tier {
	case TierStandard, TierPremium, TierVIP:
	default:
		return fmt.Errorf("%w: account %s has tier %q", ErrInvalidAccount, a.ID, a.Tier)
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
