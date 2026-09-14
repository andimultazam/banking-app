package domain

import (
	"errors"
	"math"
	"testing"
	"time"
)

func usd(t *testing.T, s string) Money {
	t.Helper()
	m, err := ParseMoney(s)
	if err != nil {
		t.Fatalf("ParseMoney(%q): %v", s, err)
	}
	return m
}

// testEntry builds an entry directly so a test can use amounts the operation
// constructors would refuse, such as the negative amount of a withdrawal.
func testEntry(t *testing.T, accountID, amount string) Entry {
	t.Helper()
	return Entry{
		ID:        "entry-" + amount,
		AccountID: accountID,
		Amount:    usd(t, amount),
		CreatedAt: time.Now().UTC(),
	}
}

func TestAccountBalance(t *testing.T) {
	account := Account{ID: "acc-1", Owner: "alice", Currency: "USD"}

	tests := map[string]struct {
		amounts []string
		want    string
	}{
		"no entries":         {nil, "0.00 USD"},
		"single entry":       {[]string{"100.00 USD"}, "100.00 USD"},
		"several credits":    {[]string{"100.00 USD", "1.00 USD", "0.50 USD"}, "101.50 USD"},
		"credits and debits": {[]string{"100.00 USD", "-30.00 USD", "5.00 USD"}, "75.00 USD"},
		"nets to zero":       {[]string{"100.00 USD", "-100.00 USD"}, "0.00 USD"},
		"goes negative":      {[]string{"10.00 USD", "-30.00 USD"}, "-20.00 USD"},
		"sub-unit amounts":   {[]string{"0.000001 USD", "0.000002 USD"}, "0.000003 USD"},
		"opening zero":       {[]string{"0.00 USD", "5.00 USD"}, "5.00 USD"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			entries := make([]Entry, 0, len(tt.amounts))
			for _, amount := range tt.amounts {
				entries = append(entries, testEntry(t, account.ID, amount))
			}
			got, err := account.Balance(entries)
			if err != nil {
				t.Fatalf("Balance: %v", err)
			}
			if got.String() != tt.want {
				t.Errorf("Balance = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestAccountBalanceRejects(t *testing.T) {
	account := Account{ID: "acc-1", Owner: "alice", Currency: "USD"}
	maxMoney, err := New(math.MaxInt64, "USD")
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	tests := map[string]struct {
		account Account
		entries []Entry
		want    error
	}{
		"entry from another account": {
			account,
			[]Entry{testEntry(t, "acc-2", "1.00 USD")},
			ErrInvalidEntry,
		},
		"entry in another currency": {
			account,
			[]Entry{testEntry(t, "acc-1", "1.00 EUR")},
			ErrCurrencyMismatch,
		},
		"account has no currency": {
			Account{ID: "acc-1", Owner: "alice"},
			nil,
			ErrInvalidCurrency,
		},
		"sum overflows": {
			account,
			[]Entry{
				{ID: "e1", AccountID: "acc-1", Amount: maxMoney, CreatedAt: time.Now()},
				{ID: "e2", AccountID: "acc-1", Amount: maxMoney, CreatedAt: time.Now()},
			},
			ErrOverflow,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := tt.account.Balance(tt.entries); !errors.Is(err, tt.want) {
				t.Errorf("Balance error = %v, want %v", err, tt.want)
			}
		})
	}
}

// The balance is a fold, so reading it must not disturb the entries it reads.
func TestAccountBalanceDoesNotMutateEntries(t *testing.T) {
	account := Account{ID: "acc-1", Owner: "alice", Currency: "USD"}
	entries := []Entry{
		testEntry(t, account.ID, "100.00 USD"),
		testEntry(t, account.ID, "-30.00 USD"),
	}
	before := []string{entries[0].Amount.String(), entries[1].Amount.String()}

	for range 3 {
		got, err := account.Balance(entries)
		if err != nil {
			t.Fatalf("Balance: %v", err)
		}
		if got.String() != "70.00 USD" {
			t.Fatalf("Balance = %s, want 70.00 USD", got)
		}
	}
	for i, want := range before {
		if got := entries[i].Amount.String(); got != want {
			t.Errorf("entry %d changed from %s to %s", i, want, got)
		}
	}
}

func TestWithdraw(t *testing.T) {
	tests := map[string]struct {
		balance, amount, wantEntry string
	}{
		"part of the balance": {"100.00 USD", "30.00 USD", "-30.00 USD"},
		"the whole balance":   {"100.00 USD", "100.00 USD", "-100.00 USD"},
		"a sub-unit":          {"1.00 USD", "0.000001 USD", "-0.000001 USD"},
		"non-USD":             {"1000.00 IDR", "250.00 IDR", "-250.00 IDR"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := Withdraw("acc-1", usd(t, tt.amount), usd(t, tt.balance))
			if err != nil {
				t.Fatalf("Withdraw: %v", err)
			}
			// The ledger stores signed movements, so a withdrawal is negative.
			if got.Amount.String() != tt.wantEntry {
				t.Errorf("entry amount = %s, want %s", got.Amount, tt.wantEntry)
			}
			if got.AccountID != "acc-1" {
				t.Errorf("entry account = %s, want acc-1", got.AccountID)
			}
		})
	}
}

func TestWithdrawRejects(t *testing.T) {
	tests := map[string]struct {
		balance, amount string
		want            error
	}{
		"more than the balance": {"100.00 USD", "100.000001 USD", ErrInsufficientFunds},
		"far more":              {"1.00 USD", "1000.00 USD", ErrInsufficientFunds},
		"from an empty account": {"0.00 USD", "0.000001 USD", ErrInsufficientFunds},
		"zero":                  {"100.00 USD", "0.00 USD", ErrInvalidAmount},
		"negative":              {"100.00 USD", "-1.00 USD", ErrInvalidAmount},
		"another currency":      {"100.00 USD", "1.00 EUR", ErrCurrencyMismatch},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := Withdraw("acc-1", usd(t, tt.amount), usd(t, tt.balance)); !errors.Is(err, tt.want) {
				t.Errorf("Withdraw error = %v, want %v", err, tt.want)
			}
		})
	}
}

// Withdrawing everything must be allowed: zero is not overdrawn.
func TestWithdrawToExactlyZero(t *testing.T) {
	account := Account{ID: "acc-1", Owner: "alice", Currency: "USD"}
	opening := testEntry(t, account.ID, "100.00 USD")

	debit, err := Withdraw(account.ID, usd(t, "100.00 USD"), usd(t, "100.00 USD"))
	if err != nil {
		t.Fatalf("Withdraw: %v", err)
	}
	balance, err := account.Balance([]Entry{opening, debit})
	if err != nil {
		t.Fatalf("Balance: %v", err)
	}
	if balance.String() != "0.00 USD" {
		t.Errorf("balance = %s, want 0.00 USD", balance)
	}
}
