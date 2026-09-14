package infrastructure

import (
	"errors"
	"sync"
	"testing"

	"banking-app/internal/domain"
)

func usd(t *testing.T, s string) domain.Money {
	t.Helper()
	m, err := domain.ParseMoney(s)
	if err != nil {
		t.Fatalf("ParseMoney(%q): %v", s, err)
	}
	return m
}

func account(t *testing.T, id, balance string) domain.Account {
	t.Helper()
	return domain.Account{ID: id, Owner: "alice", Balance: usd(t, balance)}
}

func TestCreateAndGet(t *testing.T) {
	r := NewInMemoryAccountRepo()
	want := account(t, "acc-1", "100.00 USD")

	if err := r.Create(want); err != nil {
		t.Fatalf("Create: %v", err)
	}
	got, err := r.Get("acc-1")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got != want {
		t.Errorf("Get = %+v, want %+v", got, want)
	}
}

func TestCreateDuplicate(t *testing.T) {
	r := NewInMemoryAccountRepo()
	if err := r.Create(account(t, "acc-1", "100.00 USD")); err != nil {
		t.Fatalf("Create: %v", err)
	}
	err := r.Create(account(t, "acc-1", "5.00 USD"))
	if !errors.Is(err, domain.ErrAccountExists) {
		t.Fatalf("second Create error = %v, want ErrAccountExists", err)
	}
	// The failed create must not have clobbered the stored balance.
	got, _ := r.Get("acc-1")
	if got.Balance.String() != "100.00 USD" {
		t.Errorf("balance = %s, want 100.00 USD", got.Balance)
	}
}

func TestCreateInvalid(t *testing.T) {
	r := NewInMemoryAccountRepo()
	tests := map[string]domain.Account{
		"empty id":     {ID: "", Owner: "alice", Balance: usd(t, "1.00 USD")},
		"empty owner":  {ID: "acc-1", Owner: "", Balance: usd(t, "1.00 USD")},
		"zero balance": {ID: "acc-1", Owner: "alice"}, // no currency
	}
	for name, a := range tests {
		t.Run(name, func(t *testing.T) {
			if err := r.Create(a); !errors.Is(err, domain.ErrInvalidAccount) {
				t.Errorf("Create error = %v, want ErrInvalidAccount", err)
			}
		})
	}
}

func TestGetMissing(t *testing.T) {
	r := NewInMemoryAccountRepo()
	if _, err := r.Get("nope"); !errors.Is(err, domain.ErrAccountNotFound) {
		t.Errorf("Get error = %v, want ErrAccountNotFound", err)
	}
}

func TestGetReturnsCopy(t *testing.T) {
	r := NewInMemoryAccountRepo()
	if err := r.Create(account(t, "acc-1", "100.00 USD")); err != nil {
		t.Fatalf("Create: %v", err)
	}
	got, _ := r.Get("acc-1")
	got.Balance = usd(t, "999.00 USD")
	got.Owner = "mallory"

	again, _ := r.Get("acc-1")
	if again.Balance.String() != "100.00 USD" || again.Owner != "alice" {
		t.Errorf("stored account mutated through returned copy: %+v", again)
	}
}

func TestUpdate(t *testing.T) {
	r := NewInMemoryAccountRepo()
	if err := r.Create(account(t, "acc-1", "100.00 USD")); err != nil {
		t.Fatalf("Create: %v", err)
	}
	err := r.Update("acc-1", func(a *domain.Account) error {
		sum, err := a.Balance.Add(usd(t, "0.50 USD"))
		if err != nil {
			return err
		}
		a.Balance = sum
		return nil
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	got, _ := r.Get("acc-1")
	if got.Balance.String() != "100.50 USD" {
		t.Errorf("balance = %s, want 100.50 USD", got.Balance)
	}
}

func TestUpdateMissing(t *testing.T) {
	r := NewInMemoryAccountRepo()
	called := false
	err := r.Update("nope", func(*domain.Account) error { called = true; return nil })
	if !errors.Is(err, domain.ErrAccountNotFound) {
		t.Errorf("Update error = %v, want ErrAccountNotFound", err)
	}
	if called {
		t.Error("mutate called for a missing account")
	}
}

func TestUpdateRollsBackOnError(t *testing.T) {
	r := NewInMemoryAccountRepo()
	if err := r.Create(account(t, "acc-1", "100.00 USD")); err != nil {
		t.Fatalf("Create: %v", err)
	}
	boom := errors.New("boom")
	err := r.Update("acc-1", func(a *domain.Account) error {
		a.Balance = usd(t, "0.00 USD") // mutated, but the error must discard it
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("Update error = %v, want boom", err)
	}
	got, _ := r.Get("acc-1")
	if got.Balance.String() != "100.00 USD" {
		t.Errorf("balance = %s, want 100.00 USD (mutation should be discarded)", got.Balance)
	}
}

func TestUpdateRejectsInvalid(t *testing.T) {
	r := NewInMemoryAccountRepo()
	if err := r.Create(account(t, "acc-1", "100.00 USD")); err != nil {
		t.Fatalf("Create: %v", err)
	}
	for name, mutate := range map[string]func(*domain.Account) error{
		"id change":   func(a *domain.Account) error { a.ID = "acc-2"; return nil },
		"empty owner": func(a *domain.Account) error { a.Owner = ""; return nil },
	} {
		t.Run(name, func(t *testing.T) {
			if err := r.Update("acc-1", mutate); !errors.Is(err, domain.ErrInvalidAccount) {
				t.Errorf("Update error = %v, want ErrInvalidAccount", err)
			}
			if got, _ := r.Get("acc-1"); got.Owner != "alice" {
				t.Errorf("account mutated despite error: %+v", got)
			}
			if _, err := r.Get("acc-2"); !errors.Is(err, domain.ErrAccountNotFound) {
				t.Error("id change leaked a second account")
			}
		})
	}
}

// Run with -race. Without atomic read-modify-write in Update, concurrent
// deposits lose updates and the final balance comes out short.
func TestConcurrentUpdate(t *testing.T) {
	r := NewInMemoryAccountRepo()
	if err := r.Create(account(t, "acc-1", "0.00 USD")); err != nil {
		t.Fatalf("Create: %v", err)
	}

	const n = 200
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = r.Update("acc-1", func(a *domain.Account) error {
				sum, err := a.Balance.Add(usd(t, "1.00 USD"))
				if err != nil {
					return err
				}
				a.Balance = sum
				return nil
			})
		}()
	}
	wg.Wait()

	got, _ := r.Get("acc-1")
	if want := int64(n) * 1_000_000; got.Balance.Amount() != want {
		t.Errorf("balance = %s (%d), want %d", got.Balance, got.Balance.Amount(), want)
	}
}

func TestConcurrentCreateOnlyOneWins(t *testing.T) {
	r := NewInMemoryAccountRepo()
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := r.Create(account(t, "acc-1", "1.00 USD")); err == nil {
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
}
