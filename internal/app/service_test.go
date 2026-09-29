package app

import (
	"errors"
	"sync"
	"testing"

	"banking-app/internal/domain"
	"banking-app/internal/infrastructure"
	"banking-app/internal/policy"
)

// The real implementations must satisfy the interfaces the service declares.
var (
	_ domain.AccountRepository     = (*infrastructure.InMemoryLedgerStore)(nil)
	_ domain.TransactionRepository = (*infrastructure.InMemoryLedgerStore)(nil)
	_ FeePolicyRegistry            = (*policy.TierRegistry)(nil)
	_ domain.FeePolicy             = policy.ZeroFee{}
	_ domain.FeePolicy             = policy.FlatFee{}
	_ domain.FeePolicy             = policy.TieredFee{}
	_ domain.FeePolicy             = policy.WeekendSurcharge{}
	_ domain.FeePolicy             = policy.PromoDiscount{}
	_ domain.FeePolicy             = (*policy.CompositeFeePolicy)(nil)
)

// zeroFees prices every tier at nothing, so tests that are not about fees do
// not have to care which tier an account is on.
func zeroFees() *policy.TierRegistry {
	return policy.NewTierRegistry().
		ForTier(domain.TierStandard, policy.ZeroFee{}).
		ForTier(domain.TierPremium, policy.ZeroFee{}).
		ForTier(domain.TierVIP, policy.ZeroFee{})
}

func newService() (*BankingService, *infrastructure.InMemoryLedgerStore) {
	store := infrastructure.NewInMemoryLedgerStore()
	return NewBankingService(store, store, zeroFees()), store
}

func newServiceWithFee(t *testing.T, fee string) (*BankingService, *infrastructure.InMemoryLedgerStore) {
	t.Helper()
	amount, err := domain.ParseMoney(fee)
	if err != nil {
		t.Fatalf("ParseMoney(%q): %v", fee, err)
	}
	registry := policy.StandardTierRegistry().
		ForTier(domain.TierStandard, policy.FlatFee{amount.Currency(): amount})
	store := infrastructure.NewInMemoryLedgerStore()
	return NewBankingService(store, store, registry), store
}

// openFunded opens an account and deposits into it, the usual starting point.
func openFunded(t *testing.T, s *BankingService, owner, amount, currency string) domain.Account {
	t.Helper()
	account, err := s.OpenAccount(owner, currency, domain.TierStandard)
	if err != nil {
		t.Fatalf("OpenAccount: %v", err)
	}
	if amount != "" {
		if err := s.Deposit(account.ID, amount, currency); err != nil {
			t.Fatalf("Deposit: %v", err)
		}
	}
	return account
}

func balanceOf(t *testing.T, s *BankingService, id string) string {
	t.Helper()
	balance, err := s.Balance(id)
	if err != nil {
		t.Fatalf("Balance(%s): %v", id, err)
	}
	return balance.String()
}

func systemBalance(t *testing.T, repo *infrastructure.InMemoryLedgerStore, base, currency string) string {
	t.Helper()
	balance, err := repo.Balance(domain.SystemAccountID(base, domain.Currency(currency)))
	if err != nil {
		t.Fatalf("Balance(%s): %v", base, err)
	}
	return balance.String()
}

func TestOpenAccountStartsEmpty(t *testing.T) {
	s, _ := newService()
	account, err := s.OpenAccount("alice", "USD", domain.TierStandard)
	if err != nil {
		t.Fatalf("OpenAccount: %v", err)
	}
	if account.Type != domain.TypeCustomer {
		t.Errorf("type = %s, want %s", account.Type, domain.TypeCustomer)
	}
	if got := balanceOf(t, s, account.ID); got != "0.00 USD" {
		t.Errorf("balance = %s, want 0.00 USD", got)
	}
	if history, _ := s.History(account.ID); len(history) != 0 {
		t.Errorf("got %d transactions, want 0", len(history))
	}
}

func TestOpenAccountRejects(t *testing.T) {
	s, _ := newService()
	for name, tt := range map[string]struct{ owner, currency string }{
		"empty owner":      {"", "USD"},
		"unknown currency": {"alice", "ABC"},
		"lowercase":        {"alice", "usd"},
		"empty currency":   {"alice", ""},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := s.OpenAccount(tt.owner, tt.currency, domain.TierStandard); err == nil {
				t.Error("expected an error")
			}
		})
	}
}

func TestDeposit(t *testing.T) {
	s, repo := newService()
	account := openFunded(t, s, "alice", "", "USD")

	if err := s.Deposit(account.ID, "100.00", "USD"); err != nil {
		t.Fatalf("Deposit: %v", err)
	}
	if got := balanceOf(t, s, account.ID); got != "100.00 USD" {
		t.Errorf("customer balance = %s, want 100.00 USD", got)
	}
	// The other leg: the bank now owes the customer, so its cash account is
	// down by the same amount and the pair still nets to nothing.
	if got := systemBalance(t, repo, domain.SystemCustomerDeposits, "USD"); got != "-100.00 USD" {
		t.Errorf("bank cash = %s, want -100.00 USD", got)
	}

	history, _ := s.History(account.ID)
	if len(history) != 1 {
		t.Fatalf("got %d transactions, want 1", len(history))
	}
	if history[0].Type != domain.TypeDeposit {
		t.Errorf("type = %s, want %s", history[0].Type, domain.TypeDeposit)
	}
	if len(history[0].Legs) != 2 {
		t.Errorf("got %d legs, want 2", len(history[0].Legs))
	}
}

func TestDepositRejects(t *testing.T) {
	tests := map[string]struct {
		amount, currency string
		want             error
	}{
		"zero":              {"0.00", "USD", domain.ErrInvalidAmount},
		"negative":          {"-1.00", "USD", domain.ErrInvalidAmount},
		"currency mismatch": {"1.00", "EUR", domain.ErrCurrencyMismatch},
		"unknown currency":  {"1.00", "ABC", domain.ErrInvalidCurrency},
		"not a number":      {"abc", "USD", domain.ErrInvalidMoney},
		"too many decimals": {"1.2345678", "USD", domain.ErrInvalidMoney},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			s, _ := newService()
			account := openFunded(t, s, "alice", "100.00", "USD")

			if err := s.Deposit(account.ID, tt.amount, tt.currency); !errors.Is(err, tt.want) {
				t.Fatalf("Deposit error = %v, want %v", err, tt.want)
			}
			if got := balanceOf(t, s, account.ID); got != "100.00 USD" {
				t.Errorf("balance = %s, want 100.00 USD", got)
			}
		})
	}
}

func TestDepositUnknownAccount(t *testing.T) {
	s, _ := newService()
	if err := s.Deposit("nope", "1.00", "USD"); !errors.Is(err, domain.ErrAccountNotFound) {
		t.Errorf("error = %v, want ErrAccountNotFound", err)
	}
}

func TestWithdrawNoFee(t *testing.T) {
	s, repo := newService()
	account := openFunded(t, s, "alice", "100.00", "USD")

	if err := s.Withdraw(account.ID, "30.00", "USD"); err != nil {
		t.Fatalf("Withdraw: %v", err)
	}
	if got := balanceOf(t, s, account.ID); got != "70.00 USD" {
		t.Errorf("customer balance = %s, want 70.00 USD", got)
	}
	// Deposited 100 then withdrew 30: the bank holds 70 of the customer's money.
	if got := systemBalance(t, repo, domain.SystemCustomerDeposits, "USD"); got != "-70.00 USD" {
		t.Errorf("bank cash = %s, want -70.00 USD", got)
	}
	history, _ := s.History(account.ID)
	if len(history) != 2 {
		t.Fatalf("got %d transactions, want 2", len(history))
	}
	if len(history[1].Legs) != 2 {
		t.Errorf("a no-fee withdrawal has %d legs, want 2", len(history[1].Legs))
	}
}

func TestWithdrawWithFee(t *testing.T) {
	s, repo := newServiceWithFee(t, "0.50 USD")
	account := openFunded(t, s, "alice", "100.00", "USD")

	if err := s.Withdraw(account.ID, "30.00", "USD"); err != nil {
		t.Fatalf("Withdraw: %v", err)
	}
	// The customer pays the fee on top of what they take out.
	if got := balanceOf(t, s, account.ID); got != "69.50 USD" {
		t.Errorf("customer balance = %s, want 69.50 USD", got)
	}
	if got := systemBalance(t, repo, domain.SystemFeeRevenue, "USD"); got != "0.50 USD" {
		t.Errorf("fee revenue = %s, want 0.50 USD", got)
	}
	if got := systemBalance(t, repo, domain.SystemCustomerDeposits, "USD"); got != "-70.00 USD" {
		t.Errorf("bank cash = %s, want -70.00 USD", got)
	}

	history, _ := s.History(account.ID)
	withdrawal := history[len(history)-1]
	if len(withdrawal.Legs) != 3 {
		t.Fatalf("a withdrawal with a fee has %d legs, want 3", len(withdrawal.Legs))
	}
	if leg, ok := withdrawal.LegFor(account.ID); !ok || leg.Amount.String() != "-30.50 USD" {
		t.Errorf("customer leg = %s, want -30.50 USD", leg.Amount)
	}
}

func TestWithdrawFeePushesOverBalance(t *testing.T) {
	s, _ := newServiceWithFee(t, "0.50 USD")
	account := openFunded(t, s, "alice", "30.00", "USD")

	// The amount alone fits; the amount plus the fee does not.
	if err := s.Withdraw(account.ID, "30.00", "USD"); !errors.Is(err, domain.ErrInsufficientFunds) {
		t.Fatalf("error = %v, want ErrInsufficientFunds", err)
	}
	if got := balanceOf(t, s, account.ID); got != "30.00 USD" {
		t.Errorf("balance = %s, want 30.00 USD", got)
	}
	if history, _ := s.History(account.ID); len(history) != 1 {
		t.Errorf("got %d transactions, want 1", len(history))
	}
}

func TestWithdrawRejects(t *testing.T) {
	tests := map[string]struct {
		amount, currency string
		want             error
	}{
		"more than the balance": {"100.000001", "USD", domain.ErrInsufficientFunds},
		"zero":                  {"0.00", "USD", domain.ErrInvalidAmount},
		"negative":              {"-1.00", "USD", domain.ErrInvalidAmount},
		"currency mismatch":     {"1.00", "EUR", domain.ErrCurrencyMismatch},
		"not a number":          {"abc", "USD", domain.ErrInvalidMoney},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			s, _ := newService()
			account := openFunded(t, s, "alice", "100.00", "USD")

			if err := s.Withdraw(account.ID, tt.amount, tt.currency); !errors.Is(err, tt.want) {
				t.Fatalf("Withdraw error = %v, want %v", err, tt.want)
			}
			if got := balanceOf(t, s, account.ID); got != "100.00 USD" {
				t.Errorf("balance = %s, want 100.00 USD", got)
			}
		})
	}
}

func TestWithdrawWholeBalance(t *testing.T) {
	s, _ := newService()
	account := openFunded(t, s, "alice", "100.00", "USD")

	if err := s.Withdraw(account.ID, "100.00", "USD"); err != nil {
		t.Fatalf("Withdraw: %v", err)
	}
	if got := balanceOf(t, s, account.ID); got != "0.00 USD" {
		t.Errorf("balance = %s, want 0.00 USD", got)
	}
}

func TestTransfer(t *testing.T) {
	s, _ := newService()
	from := openFunded(t, s, "alice", "100.00", "USD")
	to := openFunded(t, s, "bob", "10.00", "USD")

	if err := s.Transfer(from.ID, to.ID, "30.00", "USD"); err != nil {
		t.Fatalf("Transfer: %v", err)
	}
	if got := balanceOf(t, s, from.ID); got != "70.00 USD" {
		t.Errorf("sender balance = %s, want 70.00 USD", got)
	}
	if got := balanceOf(t, s, to.ID); got != "40.00 USD" {
		t.Errorf("recipient balance = %s, want 40.00 USD", got)
	}

	// One transaction, on both ledgers, with the legs cancelling out.
	fromHistory, _ := s.History(from.ID)
	toHistory, _ := s.History(to.ID)
	transfer := fromHistory[len(fromHistory)-1]
	if transfer.ID != toHistory[len(toHistory)-1].ID {
		t.Error("the two sides recorded different transactions")
	}
	debit, _ := transfer.LegFor(from.ID)
	credit, _ := transfer.LegFor(to.ID)
	if debit.Amount.String() != "-30.00 USD" || credit.Amount.String() != "30.00 USD" {
		t.Errorf("legs = %s and %s, want -30.00 USD and 30.00 USD", debit.Amount, credit.Amount)
	}
}

func TestTransferRejects(t *testing.T) {
	tests := map[string]struct {
		amount, currency string
		want             error
	}{
		"more than the balance": {"100.000001", "USD", domain.ErrInsufficientFunds},
		"zero":                  {"0.00", "USD", domain.ErrInvalidAmount},
		"negative":              {"-1.00", "USD", domain.ErrInvalidAmount},
		"currency mismatch":     {"1.00", "EUR", domain.ErrCurrencyMismatch},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			s, _ := newService()
			from := openFunded(t, s, "alice", "100.00", "USD")
			to := openFunded(t, s, "bob", "10.00", "USD")

			if err := s.Transfer(from.ID, to.ID, tt.amount, tt.currency); !errors.Is(err, tt.want) {
				t.Fatalf("Transfer error = %v, want %v", err, tt.want)
			}
			if got := balanceOf(t, s, from.ID); got != "100.00 USD" {
				t.Errorf("sender balance = %s, want 100.00 USD", got)
			}
			if got := balanceOf(t, s, to.ID); got != "10.00 USD" {
				t.Errorf("recipient balance = %s, want 10.00 USD", got)
			}
		})
	}
}

func TestTransferToSelf(t *testing.T) {
	s, _ := newService()
	account := openFunded(t, s, "alice", "100.00", "USD")

	if err := s.Transfer(account.ID, account.ID, "10.00", "USD"); !errors.Is(err, domain.ErrInvalidTransaction) {
		t.Errorf("error = %v, want ErrInvalidTransaction", err)
	}
	if got := balanceOf(t, s, account.ID); got != "100.00 USD" {
		t.Errorf("balance = %s, want 100.00 USD", got)
	}
}

func TestTransferAcrossCurrencies(t *testing.T) {
	s, _ := newService()
	usd := openFunded(t, s, "alice", "100.00", "USD")
	idr := openFunded(t, s, "bob", "1000.00", "IDR")

	if err := s.Transfer(usd.ID, idr.ID, "10.00", "USD"); !errors.Is(err, domain.ErrCurrencyMismatch) {
		t.Errorf("error = %v, want ErrCurrencyMismatch", err)
	}
	if got := balanceOf(t, s, usd.ID); got != "100.00 USD" {
		t.Errorf("sender balance = %s, want 100.00 USD", got)
	}
	if got := balanceOf(t, s, idr.ID); got != "1000.00 IDR" {
		t.Errorf("recipient balance = %s, want 1000.00 IDR", got)
	}
}

func TestTransferUnknownAccount(t *testing.T) {
	s, _ := newService()
	account := openFunded(t, s, "alice", "100.00", "USD")

	for name, ids := range map[string][2]string{
		"unknown sender":    {"nope", account.ID},
		"unknown recipient": {account.ID, "nope"},
	} {
		t.Run(name, func(t *testing.T) {
			if err := s.Transfer(ids[0], ids[1], "1.00", "USD"); !errors.Is(err, domain.ErrAccountNotFound) {
				t.Errorf("error = %v, want ErrAccountNotFound", err)
			}
			if got := balanceOf(t, s, account.ID); got != "100.00 USD" {
				t.Errorf("balance = %s, want 100.00 USD", got)
			}
		})
	}
}

// Concurrent withdrawals must not overdraw: the balance is read and the legs
// committed under one lock inside PostTransaction.
func TestWithdrawConcurrentCannotOverdraw(t *testing.T) {
	s, _ := newService()
	account := openFunded(t, s, "alice", "100.00", "USD")

	const attempts = 200
	var wg sync.WaitGroup
	var mu sync.Mutex
	var succeeded, refused int
	for range attempts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := s.Withdraw(account.ID, "1.00", "USD")
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				succeeded++
			case errors.Is(err, domain.ErrInsufficientFunds):
				refused++
			default:
				t.Errorf("Withdraw: %v", err)
			}
		}()
	}
	wg.Wait()

	if succeeded != 100 || refused != attempts-100 {
		t.Errorf("%d succeeded and %d refused, want 100 and %d", succeeded, refused, attempts-100)
	}
	if got := balanceOf(t, s, account.ID); got != "0.00 USD" {
		t.Errorf("balance = %s, want 0.00 USD", got)
	}
}

// Every posted transaction balances, so the whole bank always nets to zero:
// every customer's money is matched by the bank's own position.
func TestLedgerAlwaysNetsToZero(t *testing.T) {
	s, repo := newServiceWithFee(t, "0.10 USD")
	a := openFunded(t, s, "alice", "100.00", "USD")
	b := openFunded(t, s, "bob", "100.00", "USD")

	const n = 100
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(3)
		go func() {
			defer wg.Done()
			if err := s.Deposit(a.ID, "1.00", "USD"); err != nil {
				t.Errorf("Deposit: %v", err)
			}
		}()
		go func() {
			defer wg.Done()
			if err := s.Withdraw(b.ID, "1.00", "USD"); err != nil && !errors.Is(err, domain.ErrInsufficientFunds) {
				t.Errorf("Withdraw: %v", err)
			}
		}()
		go func() {
			defer wg.Done()
			from, to := a.ID, b.ID
			if i%2 == 1 {
				from, to = b.ID, a.ID
			}
			if err := s.Transfer(from, to, "1.00", "USD"); err != nil && !errors.Is(err, domain.ErrInsufficientFunds) {
				t.Errorf("Transfer: %v", err)
			}
		}()
	}
	wg.Wait()

	total, err := domain.ParseMoney("0.00 USD")
	if err != nil {
		t.Fatalf("ParseMoney: %v", err)
	}
	for _, id := range []string{
		a.ID, b.ID,
		domain.SystemAccountID(domain.SystemCustomerDeposits, "USD"),
		domain.SystemAccountID(domain.SystemFeeRevenue, "USD"),
	} {
		balance, err := repo.Balance(id)
		if err != nil {
			t.Fatalf("Balance(%s): %v", id, err)
		}
		if total, err = total.Add(balance); err != nil {
			t.Fatalf("Add: %v", err)
		}
	}
	if !total.IsZero() {
		t.Errorf("the bank's books net to %s, want 0.00 USD", total)
	}
	for _, id := range []string{a.ID, b.ID} {
		if balance, _ := repo.Balance(id); balance.Amount() < 0 {
			t.Errorf("customer account %s is overdrawn: %s", id, balance)
		}
	}
}

// System accounts are the bank's own books. A caller naming one balances
// perfectly and mints money, so no ledger invariant catches it: this guard is
// the only thing that does.
func TestSystemAccountsAreNotAddressable(t *testing.T) {
	deposits := domain.SystemAccountID(domain.SystemCustomerDeposits, "USD")
	revenue := domain.SystemAccountID(domain.SystemFeeRevenue, "USD")

	for _, systemID := range []string{deposits, revenue} {
		t.Run(systemID, func(t *testing.T) {
			s, accounts := newService()
			mallory := openFunded(t, s, "mallory", "1.00", "USD")

			operations := map[string]func() error{
				"transfer out of it": func() error { return s.Transfer(systemID, mallory.ID, "1000000.00", "USD") },
				"transfer into it":   func() error { return s.Transfer(mallory.ID, systemID, "1.00", "USD") },
				"deposit into it":    func() error { return s.Deposit(systemID, "1000000.00", "USD") },
				"withdraw from it":   func() error { return s.Withdraw(systemID, "1000000.00", "USD") },
			}
			for name, operation := range operations {
				t.Run(name, func(t *testing.T) {
					if err := operation(); !errors.Is(err, domain.ErrInvalidAccount) {
						t.Fatalf("error = %v, want ErrInvalidAccount", err)
					}
				})
			}

			// Nothing moved on either side.
			if got := balanceOf(t, s, mallory.ID); got != "1.00 USD" {
				t.Errorf("customer balance = %s, want 1.00 USD", got)
			}
			if balance, err := accounts.Balance(deposits); err == nil && balance.String() != "-1.00 USD" {
				t.Errorf("customer deposits = %s, want -1.00 USD", balance)
			}
		})
	}
}

// A normal transfer between two customers must still work.
func TestGuardDoesNotBlockCustomerTransfers(t *testing.T) {
	s, _ := newService()
	alice := openFunded(t, s, "alice", "100.00", "USD")
	bob := openFunded(t, s, "bob", "", "USD")

	if err := s.Transfer(alice.ID, bob.ID, "30.00", "USD"); err != nil {
		t.Fatalf("Transfer: %v", err)
	}
	if got := balanceOf(t, s, bob.ID); got != "30.00 USD" {
		t.Errorf("balance = %s, want 30.00 USD", got)
	}
}

func TestOpenAccountNumbersRunInSequence(t *testing.T) {
	s, _ := newService()

	alice, err := s.OpenAccount("alice", "USD", domain.TierStandard)
	if err != nil {
		t.Fatalf("OpenAccount: %v", err)
	}
	bob, err := s.OpenAccount("bob", "USD", domain.TierStandard)
	if err != nil {
		t.Fatalf("OpenAccount: %v", err)
	}
	if alice.ID != "1000000" || bob.ID != "1000001" {
		t.Errorf("account numbers = %s and %s, want 1000000 and 1000001", alice.ID, bob.ID)
	}
}

// Opening accounts at once must not hand two customers the same number.
func TestOpenAccountConcurrentNumbersAreUnique(t *testing.T) {
	s, store := newService()

	const n = 200
	ids := make([]string, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			account, err := s.OpenAccount("alice", "USD", domain.TierStandard)
			if err != nil {
				t.Errorf("OpenAccount: %v", err)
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
		if _, err := store.GetAccount(id); err != nil {
			t.Errorf("GetAccount(%s): %v", id, err)
		}
	}
}
