package infrastructure

import (
	"errors"
	"sync"
	"testing"

	"banking-app/internal/domain"
)

func money(t *testing.T, s string) domain.Money {
	t.Helper()
	m, err := domain.ParseMoney(s)
	if err != nil {
		t.Fatalf("ParseMoney(%q): %v", s, err)
	}
	return m
}

func entry(t *testing.T, accountID, amount string) domain.Entry {
	t.Helper()
	e, err := domain.NewEntry(accountID, money(t, amount))
	if err != nil {
		t.Fatalf("NewEntry(%q, %q): %v", accountID, amount, err)
	}
	return e
}

// newRepo returns a repo holding one USD account with the given opening balance.
func newRepo(t *testing.T, opening string) (*InMemoryAccountRepo, domain.Account) {
	t.Helper()
	r := NewInMemoryAccountRepo()
	account := domain.Account{ID: "acc-1", Owner: "alice", Currency: "USD"}
	if err := r.Create(account, entry(t, account.ID, opening)); err != nil {
		t.Fatalf("Create: %v", err)
	}
	return r, account
}

// deposit appends a fixed credit, the common case in these tests.
func deposit(t *testing.T, r *InMemoryAccountRepo, accountID, amount string) (domain.Entry, error) {
	t.Helper()
	return r.Append(accountID, func(domain.Money) (domain.Entry, error) {
		return domain.Deposit(accountID, money(t, amount))
	})
}

func TestCreateAndGet(t *testing.T) {
	r, want := newRepo(t, "100.00 USD")

	got, err := r.Get(want.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got != want {
		t.Errorf("Get = %+v, want %+v", got, want)
	}
	balance, err := r.Balance(want.ID)
	if err != nil {
		t.Fatalf("Balance: %v", err)
	}
	if balance.String() != "100.00 USD" {
		t.Errorf("Balance = %s, want 100.00 USD", balance)
	}
}

func TestCreateRecordsOpeningEntry(t *testing.T) {
	r, account := newRepo(t, "100.00 USD")

	entries, err := r.Entries(account.ID)
	if err != nil {
		t.Fatalf("Entries: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("got %d entries, want 1", len(entries))
	}
	if entries[0].Amount.String() != "100.00 USD" {
		t.Errorf("opening entry = %s, want 100.00 USD", entries[0].Amount)
	}
}

func TestCreateDuplicate(t *testing.T) {
	r, account := newRepo(t, "100.00 USD")

	err := r.Create(account, entry(t, account.ID, "5.00 USD"))
	if !errors.Is(err, domain.ErrAccountExists) {
		t.Fatalf("second Create error = %v, want ErrAccountExists", err)
	}
	// The failed create must not have touched the existing ledger.
	balance, _ := r.Balance(account.ID)
	if balance.String() != "100.00 USD" {
		t.Errorf("balance = %s, want 100.00 USD", balance)
	}
	if entries, _ := r.Entries(account.ID); len(entries) != 1 {
		t.Errorf("got %d entries, want 1", len(entries))
	}
}

func TestCreateInvalid(t *testing.T) {
	valid := domain.Account{ID: "acc-1", Owner: "alice", Currency: "USD"}
	tests := map[string]struct {
		account domain.Account
		opening domain.Entry
		want    error
	}{
		"empty id":      {domain.Account{Owner: "alice", Currency: "USD"}, entry(t, "acc-1", "1.00 USD"), domain.ErrInvalidAccount},
		"empty owner":   {domain.Account{ID: "acc-1", Currency: "USD"}, entry(t, "acc-1", "1.00 USD"), domain.ErrInvalidAccount},
		"no currency":   {domain.Account{ID: "acc-1", Owner: "alice"}, entry(t, "acc-1", "1.00 USD"), domain.ErrInvalidAccount},
		"zero entry":    {valid, domain.Entry{}, domain.ErrInvalidEntry},
		"foreign entry": {valid, entry(t, "acc-2", "1.00 USD"), domain.ErrInvalidEntry},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := NewInMemoryAccountRepo()
			if err := r.Create(tt.account, tt.opening); !errors.Is(err, tt.want) {
				t.Errorf("Create error = %v, want %v", err, tt.want)
			}
			if _, err := r.Get("acc-1"); !errors.Is(err, domain.ErrAccountNotFound) {
				t.Error("rejected account was stored")
			}
		})
	}
}

func TestGetMissing(t *testing.T) {
	r := NewInMemoryAccountRepo()
	for name, err := range map[string]error{
		"Get":     func() error { _, e := r.Get("nope"); return e }(),
		"Balance": func() error { _, e := r.Balance("nope"); return e }(),
		"Entries": func() error { _, e := r.Entries("nope"); return e }(),
		"Append":  func() error { _, e := deposit(t, r, "nope", "1.00 USD"); return e }(),
	} {
		if !errors.Is(err, domain.ErrAccountNotFound) {
			t.Errorf("%s error = %v, want ErrAccountNotFound", name, err)
		}
	}
}

func TestEntriesReturnsCopy(t *testing.T) {
	r, account := newRepo(t, "100.00 USD")

	entries, _ := r.Entries(account.ID)
	entries = append(entries, entry(t, account.ID, "999.00 USD"))
	entries[0].Amount = money(t, "0.00 USD")

	again, _ := r.Entries(account.ID)
	if len(again) != 1 || again[0].Amount.String() != "100.00 USD" {
		t.Errorf("ledger mutated through returned slice: %+v", again)
	}
	if balance, _ := r.Balance(account.ID); balance.String() != "100.00 USD" {
		t.Errorf("balance = %s, want 100.00 USD", balance)
	}
}

func TestAppend(t *testing.T) {
	r, account := newRepo(t, "100.00 USD")

	got, err := deposit(t, r, account.ID, "0.50 USD")
	if err != nil {
		t.Fatalf("Append: %v", err)
	}
	if got.Amount.String() != "0.50 USD" {
		t.Errorf("entry amount = %s, want 0.50 USD", got.Amount)
	}
	balance, _ := r.Balance(account.ID)
	if balance.String() != "100.50 USD" {
		t.Errorf("balance = %s, want 100.50 USD", balance)
	}
	entries, _ := r.Entries(account.ID)
	if len(entries) != 2 {
		t.Fatalf("got %d entries, want 2", len(entries))
	}
	if entries[1].ID != got.ID {
		t.Errorf("last entry = %s, want the appended %s", entries[1].ID, got.ID)
	}
}

func TestAppendSeesCurrentBalance(t *testing.T) {
	r, account := newRepo(t, "100.00 USD")
	if _, err := deposit(t, r, account.ID, "5.00 USD"); err != nil {
		t.Fatalf("Append: %v", err)
	}

	var seen domain.Money
	if _, err := r.Append(account.ID, func(balance domain.Money) (domain.Entry, error) {
		seen = balance
		return domain.Deposit(account.ID, money(t, "1.00 USD"))
	}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if seen.String() != "105.00 USD" {
		t.Errorf("build saw balance %s, want 105.00 USD", seen)
	}
}

func TestAppendRejects(t *testing.T) {
	boom := errors.New("boom")
	tests := map[string]struct {
		build func(accountID string) func(domain.Money) (domain.Entry, error)
		want  error
	}{
		"build error": {func(id string) func(domain.Money) (domain.Entry, error) {
			return func(domain.Money) (domain.Entry, error) { return domain.Entry{}, boom }
		}, boom},
		"invalid entry": {func(id string) func(domain.Money) (domain.Entry, error) {
			return func(domain.Money) (domain.Entry, error) { return domain.Entry{}, nil }
		}, domain.ErrInvalidEntry},
		"foreign account": {func(id string) func(domain.Money) (domain.Entry, error) {
			return func(domain.Money) (domain.Entry, error) { return domain.Deposit("acc-2", money(t, "1.00 USD")) }
		}, domain.ErrInvalidEntry},
		"foreign currency": {func(id string) func(domain.Money) (domain.Entry, error) {
			return func(domain.Money) (domain.Entry, error) { return domain.Deposit(id, money(t, "1.00 EUR")) }
		}, domain.ErrCurrencyMismatch},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r, account := newRepo(t, "100.00 USD")

			if _, err := r.Append(account.ID, tt.build(account.ID)); !errors.Is(err, tt.want) {
				t.Fatalf("Append error = %v, want %v", err, tt.want)
			}
			// A rejected entry must never reach the ledger.
			if entries, _ := r.Entries(account.ID); len(entries) != 1 {
				t.Errorf("got %d entries, want 1", len(entries))
			}
			if balance, _ := r.Balance(account.ID); balance.String() != "100.00 USD" {
				t.Errorf("balance = %s, want 100.00 USD", balance)
			}
		})
	}
}

// Without the balance read and the append sharing one lock, concurrent writers
// see stale balances and the ledger ends up inconsistent with its entries.
func TestConcurrentAppend(t *testing.T) {
	r, account := newRepo(t, "0.00 USD")

	const n = 200
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := deposit(t, r, account.ID, "1.00 USD"); err != nil {
				t.Errorf("Append: %v", err)
			}
		}()
	}
	wg.Wait()

	balance, _ := r.Balance(account.ID)
	if balance.String() != "200.00 USD" {
		t.Errorf("balance = %s, want 200.00 USD", balance)
	}
	entries, _ := r.Entries(account.ID)
	if len(entries) != n+1 { // n deposits plus the opening entry
		t.Errorf("got %d entries, want %d", len(entries), n+1)
	}
}

func TestConcurrentCreateOnlyOneWins(t *testing.T) {
	r := NewInMemoryAccountRepo()
	account := domain.Account{ID: "acc-1", Owner: "alice", Currency: "USD"}

	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := r.Create(account, entry(t, account.ID, "1.00 USD")); err == nil {
				mu.Lock()
				wins++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if wins != 1 {
		t.Errorf("successful creates = %d, want 1", wins)
	}
	if entries, _ := r.Entries(account.ID); len(entries) != 1 {
		t.Errorf("got %d entries, want 1", len(entries))
	}
}
