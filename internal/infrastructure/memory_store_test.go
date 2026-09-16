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

// fund opens an account and puts money in it against the bank's cash account.
func fund(t *testing.T, store *InMemoryLedgerStore, owner, amount string) domain.Account {
	t.Helper()
	proposed, err := domain.NewAccount(owner, money(t, amount).Currency(), domain.TierStandard)
	if err != nil {
		t.Fatalf("NewAccount: %v", err)
	}
	account, err := store.CreateAccount(proposed)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	opening := money(t, amount)
	if opening.IsZero() {
		return account
	}
	debit, err := opening.Neg()
	if err != nil {
		t.Fatalf("Neg: %v", err)
	}
	transaction, err := domain.NewTransaction(domain.NewID(), domain.TypeDeposit, []domain.Leg{
		{AccountID: account.ID, Amount: opening},
		{AccountID: domain.SystemAccountID(domain.SystemCustomerDeposits, opening.Currency()), Amount: debit},
	})
	if err != nil {
		t.Fatalf("NewTransaction: %v", err)
	}
	if err := store.PostTransaction(transaction); err != nil {
		t.Fatalf("Post: %v", err)
	}
	return account
}

func transfer(t *testing.T, from, to string, amount string) domain.Transaction {
	t.Helper()
	credit := money(t, amount)
	debit, err := credit.Neg()
	if err != nil {
		t.Fatalf("Neg: %v", err)
	}
	transaction, err := domain.NewTransaction(domain.NewID(), domain.TypeTransfer, []domain.Leg{
		{AccountID: from, Amount: debit},
		{AccountID: to, Amount: credit},
	})
	if err != nil {
		t.Fatalf("NewTransaction: %v", err)
	}
	return transaction
}

func TestCreateAccountAndGet(t *testing.T) {
	store := NewInMemoryLedgerStore()
	account := fund(t, store, "alice", "0.00 USD")

	got, err := store.GetAccount(account.ID)
	if err != nil {
		t.Fatalf("GetAccount: %v", err)
	}
	if got != account {
		t.Errorf("GetAccount = %+v, want %+v", got, account)
	}
	if _, err := store.CreateAccount(account); !errors.Is(err, domain.ErrAccountExists) {
		t.Errorf("duplicate Create = %v, want ErrAccountExists", err)
	}
}

func TestMissingAccount(t *testing.T) {
	store := NewInMemoryLedgerStore()
	for name, err := range map[string]error{
		"Get":        func() error { _, e := store.GetAccount("nope"); return e }(),
		"Balance":    func() error { _, e := store.Balance("nope"); return e }(),
		"ForAccount": func() error { _, e := store.TransactionsFor("nope"); return e }(),
	} {
		if !errors.Is(err, domain.ErrAccountNotFound) {
			t.Errorf("%s error = %v, want ErrAccountNotFound", name, err)
		}
	}
}

func TestPostOpensSystemAccountsOnDemand(t *testing.T) {
	store := NewInMemoryLedgerStore()
	account := fund(t, store, "alice", "100.00 USD")

	cashID := domain.SystemAccountID(domain.SystemCustomerDeposits, "USD")
	cash, err := store.GetAccount(cashID)
	if err != nil {
		t.Fatalf("the bank's cash account was never opened: %v", err)
	}
	if cash.Type != domain.TypeSystem {
		t.Errorf("type = %s, want %s", cash.Type, domain.TypeSystem)
	}
	balance, _ := store.Balance(cashID)
	if balance.String() != "-100.00 USD" {
		t.Errorf("bank cash = %s, want -100.00 USD", balance)
	}
	if got, _ := store.Balance(account.ID); got.String() != "100.00 USD" {
		t.Errorf("customer balance = %s, want 100.00 USD", got)
	}
}

// A missing customer account is an error; only system ids open themselves, so a
// typo cannot quietly become a new ledgestore.
func TestPostRejectsUnknownCustomerAccount(t *testing.T) {
	store := NewInMemoryLedgerStore()
	account := fund(t, store, "alice", "100.00 USD")

	err := store.PostTransaction(transfer(t, account.ID, "acc-typo", "10.00 USD"))
	if !errors.Is(err, domain.ErrAccountNotFound) {
		t.Fatalf("error = %v, want ErrAccountNotFound", err)
	}
	if got, _ := store.Balance(account.ID); got.String() != "100.00 USD" {
		t.Errorf("balance = %s, want 100.00 USD", got)
	}
}

func TestPostRejects(t *testing.T) {
	t.Run("overdraw", func(t *testing.T) {
		store := NewInMemoryLedgerStore()
		from := fund(t, store, "alice", "10.00 USD")
		to := fund(t, store, "bob", "0.00 USD")

		if err := store.PostTransaction(transfer(t, from.ID, to.ID, "10.000001 USD")); !errors.Is(err, domain.ErrInsufficientFunds) {
			t.Fatalf("error = %v, want ErrInsufficientFunds", err)
		}
		// Neither side may have moved.
		if got, _ := store.Balance(from.ID); got.String() != "10.00 USD" {
			t.Errorf("sender balance = %s, want 10.00 USD", got)
		}
		if got, _ := store.Balance(to.ID); got.String() != "0.00 USD" {
			t.Errorf("recipient balance = %s, want 0.00 USD", got)
		}
		if history, _ := store.TransactionsFor(to.ID); len(history) != 0 {
			t.Errorf("recipient has %d transactions, want 0", len(history))
		}
	})

	t.Run("currency does not match the account", func(t *testing.T) {
		store := NewInMemoryLedgerStore()
		from := fund(t, store, "alice", "100.00 USD")
		to := fund(t, store, "bob", "100.00 IDR")

		if err := store.PostTransaction(transfer(t, from.ID, to.ID, "10.00 USD")); !errors.Is(err, domain.ErrCurrencyMismatch) {
			t.Fatalf("error = %v, want ErrCurrencyMismatch", err)
		}
		if got, _ := store.Balance(from.ID); got.String() != "100.00 USD" {
			t.Errorf("sender balance = %s, want 100.00 USD", got)
		}
	})

	t.Run("already posted", func(t *testing.T) {
		store := NewInMemoryLedgerStore()
		from := fund(t, store, "alice", "100.00 USD")
		to := fund(t, store, "bob", "0.00 USD")

		transaction := transfer(t, from.ID, to.ID, "10.00 USD")
		if err := store.PostTransaction(transaction); err != nil {
			t.Fatalf("Post: %v", err)
		}
		// Posting the same transaction twice must not move the money twice.
		if err := store.PostTransaction(transaction); !errors.Is(err, domain.ErrInvalidTransaction) {
			t.Fatalf("second post = %v, want ErrInvalidTransaction", err)
		}
		if got, _ := store.Balance(to.ID); got.String() != "10.00 USD" {
			t.Errorf("recipient balance = %s, want 10.00 USD", got)
		}
	})
}

func TestTransactionsRecordsBothSides(t *testing.T) {
	store := NewInMemoryLedgerStore()
	from := fund(t, store, "alice", "100.00 USD")
	to := fund(t, store, "bob", "0.00 USD")

	transaction := transfer(t, from.ID, to.ID, "10.00 USD")
	if err := store.PostTransaction(transaction); err != nil {
		t.Fatalf("Post: %v", err)
	}
	for _, id := range []string{from.ID, to.ID} {
		history, err := store.TransactionsFor(id)
		if err != nil {
			t.Fatalf("ForAccount(%s): %v", id, err)
		}
		last := history[len(history)-1]
		if last.ID != transaction.ID {
			t.Errorf("account %s last saw %s, want %s", id, last.ID, transaction.ID)
		}
	}
	stored, err := store.GetTransaction(transaction.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if stored.ID != transaction.ID || len(stored.Legs) != 2 {
		t.Errorf("stored transaction = %+v", stored)
	}
}

// Concurrent posts against one account must serialise, so the balance never
// goes below zero and no transaction is half-recorded.
func TestPostConcurrent(t *testing.T) {
	store := NewInMemoryLedgerStore()
	from := fund(t, store, "alice", "100.00 USD")
	to := fund(t, store, "bob", "0.00 USD")

	const attempts = 200
	var wg sync.WaitGroup
	var mu sync.Mutex
	posted := 0
	for range attempts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := store.PostTransaction(transfer(t, from.ID, to.ID, "1.00 USD"))
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				posted++
			case errors.Is(err, domain.ErrInsufficientFunds):
			default:
				t.Errorf("Post: %v", err)
			}
		}()
	}
	wg.Wait()

	if posted != 100 {
		t.Errorf("%d transfers posted, want 100", posted)
	}
	fromBalance, _ := store.Balance(from.ID)
	toBalance, _ := store.Balance(to.ID)
	if fromBalance.String() != "0.00 USD" {
		t.Errorf("sender balance = %s, want 0.00 USD", fromBalance)
	}
	if toBalance.String() != "100.00 USD" {
		t.Errorf("recipient balance = %s, want 100.00 USD", toBalance)
	}
	if history, _ := store.TransactionsFor(to.ID); len(history) != posted {
		t.Errorf("recipient has %d transactions, want %d", len(history), posted)
	}
}

// Account numbers come from a sequence, the way a database would issue them:
// the caller never supplies or asks for one.
func TestCreateAccountIssuesNumbersInSequence(t *testing.T) {
	store := NewInMemoryLedgerStore()

	for _, want := range []string{"1000000", "1000001", "1000002"} {
		proposed, err := domain.NewAccount("alice", "USD", domain.TierStandard)
		if err != nil {
			t.Fatalf("NewAccount: %v", err)
		}
		if proposed.ID != "" {
			t.Fatalf("a new account already carried the number %s", proposed.ID)
		}
		account, err := store.CreateAccount(proposed)
		if err != nil {
			t.Fatalf("CreateAccount: %v", err)
		}
		if account.ID != want {
			t.Errorf("account number = %s, want %s", account.ID, want)
		}
	}
	// A fresh store starts over; numbers are the store's, not the process's.
	fresh, _ := domain.NewAccount("alice", "USD", domain.TierStandard)
	stored, err := NewInMemoryLedgerStore().CreateAccount(fresh)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	if stored.ID != "1000000" {
		t.Errorf("a new store started at %s, want 1000000", stored.ID)
	}
}

// An account that already carries a number keeps it, so the bank's own
// accounts and anything restored from elsewhere go in unchanged.
func TestCreateAccountKeepsAnExistingNumber(t *testing.T) {
	store := NewInMemoryLedgerStore()

	system, err := domain.NewSystemAccount(domain.SystemAccountID(domain.SystemFeeRevenue, "USD"), "USD")
	if err != nil {
		t.Fatalf("NewSystemAccount: %v", err)
	}
	stored, err := store.CreateAccount(system)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	if stored.ID != system.ID {
		t.Errorf("account number = %s, want %s", stored.ID, system.ID)
	}
}

// Numbers must never be handed out twice, however many callers open at once.
func TestCreateAccountConcurrentNumbersAreUnique(t *testing.T) {
	store := NewInMemoryLedgerStore()

	const n = 500
	ids := make([]string, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			proposed, err := domain.NewAccount("alice", "USD", domain.TierStandard)
			if err != nil {
				t.Errorf("NewAccount: %v", err)
				return
			}
			account, err := store.CreateAccount(proposed)
			if err != nil {
				t.Errorf("CreateAccount: %v", err)
				return
			}
			ids[i] = account.ID
		}()
	}
	wg.Wait()

	seen := make(map[string]bool, n)
	for _, id := range ids {
		if id == "" {
			t.Fatal("an account was never opened")
		}
		if seen[id] {
			t.Fatalf("account number %s was issued twice", id)
		}
		seen[id] = true
	}
	if len(seen) != n {
		t.Errorf("got %d distinct numbers, want %d", len(seen), n)
	}
}
