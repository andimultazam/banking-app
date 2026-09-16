package domain

import (
	"errors"
	"testing"
)

func usd(t *testing.T, s string) Money {
	t.Helper()
	m, err := ParseMoney(s)
	if err != nil {
		t.Fatalf("ParseMoney(%q): %v", s, err)
	}
	return m
}

func legs(t *testing.T, pairs ...string) []Leg {
	t.Helper()
	if len(pairs)%2 != 0 {
		t.Fatalf("legs needs account/amount pairs, got %d values", len(pairs))
	}
	out := make([]Leg, 0, len(pairs)/2)
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, Leg{AccountID: pairs[i], Amount: usd(t, pairs[i+1])})
	}
	return out
}

func TestNewTransaction(t *testing.T) {
	tests := map[string][]Leg{
		"two legs": legs(t, "acc-1", "-10.00 USD", "acc-2", "10.00 USD"),
		"with a fee": legs(t, "acc-1", "-10.50 USD",
			"SYSTEM_BANK_CASH:USD", "10.00 USD",
			"SYSTEM_FEE_REVENUE:USD", "0.50 USD"),
		"sub-unit":           legs(t, "acc-1", "-0.000001 USD", "acc-2", "0.000001 USD"),
		"same account twice": legs(t, "acc-1", "-10.00 USD", "acc-1", "4.00 USD", "acc-2", "6.00 USD"),
	}
	for name, in := range tests {
		t.Run(name, func(t *testing.T) {
			transaction, err := NewTransaction(NewID(), TypeTransfer, in)
			if err != nil {
				t.Fatalf("NewTransaction: %v", err)
			}
			if len(transaction.Legs) != len(in) {
				t.Errorf("got %d legs, want %d", len(transaction.Legs), len(in))
			}
			// Every leg gets an id, and they all share one timestamp.
			seen := map[string]bool{}
			for _, leg := range transaction.Legs {
				if leg.ID == "" {
					t.Error("leg has no id")
				}
				if seen[leg.ID] {
					t.Errorf("duplicate leg id %q", leg.ID)
				}
				seen[leg.ID] = true
			}
			if transaction.CreatedAt.IsZero() {
				t.Error("transaction has no timestamp")
			}
		})
	}
}

func TestNewTransactionRejects(t *testing.T) {
	tests := map[string]struct {
		id      string
		txnType TransactionType
		legs    []Leg
		want    error
	}{
		"does not balance": {NewID(), TypeTransfer,
			legs(t, "acc-1", "-10.00 USD", "acc-2", "9.00 USD"), ErrInvalidTransaction},
		"both legs positive": {NewID(), TypeTransfer,
			legs(t, "acc-1", "10.00 USD", "acc-2", "10.00 USD"), ErrInvalidTransaction},
		"mixed currencies": {NewID(), TypeTransfer,
			[]Leg{{AccountID: "acc-1", Amount: usd(t, "-10.00 USD")}, {AccountID: "acc-2", Amount: usd(t, "10.00 EUR")}},
			ErrCurrencyMismatch},
		"single leg": {NewID(), TypeTransfer, legs(t, "acc-1", "10.00 USD"), ErrInvalidTransaction},
		"no legs":    {NewID(), TypeTransfer, nil, ErrInvalidTransaction},
		"empty id":   {"", TypeTransfer, legs(t, "acc-1", "-1.00 USD", "acc-2", "1.00 USD"), ErrInvalidTransaction},
		"no kind":    {NewID(), "", legs(t, "acc-1", "-1.00 USD", "acc-2", "1.00 USD"), ErrInvalidTransaction},
		"leg with no account": {NewID(), TypeTransfer,
			[]Leg{{AccountID: "", Amount: usd(t, "-1.00 USD")}, {AccountID: "acc-2", Amount: usd(t, "1.00 USD")}},
			ErrInvalidTransaction},
		"leg moving nothing": {NewID(), TypeTransfer,
			legs(t, "acc-1", "-1.00 USD", "acc-2", "1.00 USD", "acc-3", "0.00 USD"), ErrInvalidAmount},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := NewTransaction(tt.id, tt.txnType, tt.legs); !errors.Is(err, tt.want) {
				t.Errorf("NewTransaction error = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestAccountCanHold(t *testing.T) {
	customer := Account{ID: "acc-1", Owner: "alice", Currency: "USD", Type: TypeCustomer, Tier: TierStandard}
	system := Account{ID: SystemCustomerDeposits + ":USD", Owner: "bank", Currency: "USD", Type: TypeSystem}

	if err := customer.CanHold(usd(t, "0.00 USD")); err != nil {
		t.Errorf("a customer may hold zero: %v", err)
	}
	if err := customer.CanHold(usd(t, "-0.000001 USD")); !errors.Is(err, ErrInsufficientFunds) {
		t.Errorf("error = %v, want ErrInsufficientFunds", err)
	}
	// The bank's cash account goes negative as deposits arrive; that is the
	// bank owing its customers, not an overdraft.
	if err := system.CanHold(usd(t, "-1000000.00 USD")); err != nil {
		t.Errorf("a system account may go negative: %v", err)
	}
}

// CanHold trusts Type to decide who may go negative, so Validate must refuse an
// account whose id and type disagree. Otherwise a customer-shaped account could
// declare itself a system account and take an unlimited overdraft.
func TestValidateRejectsMismatchedIDAndType(t *testing.T) {
	tests := map[string]Account{
		"customer id claiming to be a system account": {
			ID: NewID(), Owner: "mallory", Currency: "USD", Type: TypeSystem, Tier: TierStandard,
		},
		"system id claiming to be a customer account": {
			ID: SystemAccountID(SystemCustomerDeposits, "USD"), Owner: "mallory", Currency: "USD", Type: TypeCustomer, Tier: TierStandard,
		},
	}
	for name, account := range tests {
		t.Run(name, func(t *testing.T) {
			if err := account.Validate(); !errors.Is(err, ErrInvalidAccount) {
				t.Errorf("Validate error = %v, want ErrInvalidAccount", err)
			}
		})
	}

	// The honest pairings still pass.
	customer, err := NewAccount("alice", "USD", TierStandard)
	if err != nil {
		t.Fatalf("NewAccount: %v", err)
	}
	// A new account has no number until the store issues one, so it is not yet
	// storable; with one, it is.
	if err := customer.Validate(); err == nil {
		t.Error("an account with no number was accepted as storable")
	}
	customer.ID = "1000000"
	if err := customer.Validate(); err != nil {
		t.Errorf("a customer account was rejected: %v", err)
	}
	system, err := NewSystemAccount(SystemAccountID(SystemCustomerDeposits, "USD"), "USD")
	if err != nil {
		t.Fatalf("NewSystemAccount: %v", err)
	}
	if err := system.Validate(); err != nil {
		t.Errorf("a system account was rejected: %v", err)
	}
}
