package app

import (
	"errors"
	"slices"
	"strconv"
	"sync"
	"testing"

	"banking-app/internal/domain"
	"banking-app/internal/infrastructure"

	"github.com/google/uuid"
)

// The real repo must satisfy the interface the service declares.
var (
	_ AccountRepository = (*infrastructure.InMemoryAccountRepo)(nil)
	_ AccountFactory    = domain.AccountFactory{}
)

func money(t *testing.T, s string) domain.Money {
	t.Helper()
	m, err := domain.ParseMoney(s)
	if err != nil {
		t.Fatalf("ParseMoney(%q): %v", s, err)
	}
	return m
}

// seqAccFactory hands out predictable IDs so tests can assert on them.
func seqAccFactory() domain.AccountFactory {
	n := 0
	return domain.AccountFactory{NewID: func() string {
		n++
		return "acc-" + strconv.Itoa(n)
	}}
}

func newService() *BankingService {
	return NewBankingService(infrastructure.NewInMemoryAccountRepo(), seqAccFactory())
}

func openTestAccount(t *testing.T, s *BankingService, balance string) domain.Account {
	t.Helper()
	account, err := s.OpenAccount("alice", money(t, balance))
	if err != nil {
		t.Fatalf("OpenAccount: %v", err)
	}
	return account
}

func balanceOf(t *testing.T, s *BankingService, id string) string {
	t.Helper()
	balance, err := s.Balance(id)
	if err != nil {
		t.Fatalf("Balance: %v", err)
	}
	return balance.String()
}

func TestOpenAccount(t *testing.T) {
	repo := infrastructure.NewInMemoryAccountRepo()
	s := NewBankingService(repo, seqAccFactory())

	got, err := s.OpenAccount("alice", money(t, "100.00 USD"))
	if err != nil {
		t.Fatalf("OpenAccount: %v", err)
	}
	if got.ID != "acc-1" || got.Owner != "alice" || got.Currency != "USD" {
		t.Errorf("OpenAccount = %+v", got)
	}

	// It must actually be persisted, not just returned.
	stored, err := repo.Get(got.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if stored != got {
		t.Errorf("stored = %+v, want %+v", stored, got)
	}
	if balance := balanceOf(t, s, got.ID); balance != "100.00 USD" {
		t.Errorf("balance = %s, want 100.00 USD", balance)
	}
}

func TestOpenAccountRecordsOpeningEntry(t *testing.T) {
	s := newService()
	account := openTestAccount(t, s, "100.00 USD")

	history, err := s.History(account.ID)
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	if len(history) != 1 {
		t.Fatalf("got %d entries, want 1", len(history))
	}
	if history[0].Amount.String() != "100.00 USD" {
		t.Errorf("opening entry = %s, want 100.00 USD", history[0].Amount)
	}
	if history[0].AccountID != account.ID {
		t.Errorf("opening entry account = %s, want %s", history[0].AccountID, account.ID)
	}
	if history[0].CreatedAt.IsZero() {
		t.Error("opening entry has no timestamp")
	}
}

func TestOpenAccountAssignsDistinctIDs(t *testing.T) {
	s := newService()
	a := openTestAccount(t, s, "1.00 USD")
	b, err := s.OpenAccount("bob", money(t, "2.00 USD"))
	if err != nil {
		t.Fatalf("OpenAccount: %v", err)
	}
	if a.ID == b.ID {
		t.Errorf("both accounts got id %q", a.ID)
	}
}

func TestOpenAccountZeroOpeningBalance(t *testing.T) {
	s := newService()
	account := openTestAccount(t, s, "0.00 USD")

	if balance := balanceOf(t, s, account.ID); balance != "0.00 USD" {
		t.Errorf("balance = %s, want 0.00 USD", balance)
	}
	// Opening at zero still writes a line: the history explains the balance.
	if history, _ := s.History(account.ID); len(history) != 1 {
		t.Errorf("got %d entries, want 1", len(history))
	}
}

func TestOpenAccountRejects(t *testing.T) {
	tests := map[string]struct {
		owner   string
		opening domain.Money
	}{
		"empty owner":      {"", money(t, "1.00 USD")},
		"negative opening": {"alice", money(t, "-1.00 USD")},
		"no currency":      {"alice", domain.Money{}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			repo := infrastructure.NewInMemoryAccountRepo()
			s := NewBankingService(repo, seqAccFactory())

			if _, err := s.OpenAccount(tt.owner, tt.opening); !errors.Is(err, domain.ErrInvalidAccount) {
				t.Errorf("error = %v, want ErrInvalidAccount", err)
			}
			// A rejected account must not reach the repo.
			if _, err := repo.Get("acc-1"); !errors.Is(err, domain.ErrAccountNotFound) {
				t.Error("rejected account was persisted")
			}
		})
	}
}

// stubRepo lets the test drive the failure path of Create.
type stubRepo struct {
	AccountRepository
	err error
}

func (r stubRepo) Create(domain.Account, domain.Entry) error { return r.err }

func TestOpenAccountPropagatesRepoError(t *testing.T) {
	boom := errors.New("boom")
	s := NewBankingService(stubRepo{err: boom}, seqAccFactory())

	got, err := s.OpenAccount("alice", money(t, "1.00 USD"))
	if !errors.Is(err, boom) {
		t.Errorf("error = %v, want boom", err)
	}
	if got != (domain.Account{}) {
		t.Errorf("account = %+v, want zero value on error", got)
	}
}

func TestDeposit(t *testing.T) {
	tests := map[string]struct {
		opening, amount, currency, want string
	}{
		"whole units":       {"100.00 USD", "50.00", "USD", "150.00 USD"},
		"onto zero balance": {"0.00 USD", "50.00", "USD", "50.00 USD"},
		"no decimal point":  {"0.00 USD", "50", "USD", "50.00 USD"},
		"single decimal":    {"0.00 USD", "0.5", "USD", "0.50 USD"},
		"sub-cent":          {"0.00 USD", "0.000001", "USD", "0.000001 USD"},
		"leading zeros":     {"0.00 USD", "007.50", "USD", "7.50 USD"},
		"many decimals":     {"0.00 USD", "1.123456", "USD", "1.123456 USD"},
		"non-USD currency":  {"1000.00 IDR", "500.00", "IDR", "1500.00 IDR"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			s := newService()
			account := openTestAccount(t, s, tt.opening)

			got, err := s.Deposit(account.ID, tt.amount, tt.currency)
			if err != nil {
				t.Fatalf("Deposit(%q, %q): %v", tt.amount, tt.currency, err)
			}
			if got.AccountID != account.ID {
				t.Errorf("entry account = %s, want %s", got.AccountID, account.ID)
			}
			if balance := balanceOf(t, s, account.ID); balance != tt.want {
				t.Errorf("balance = %s, want %s", balance, tt.want)
			}
			// The deposit must be on the record, not just reflected in a total.
			history, _ := s.History(account.ID)
			if len(history) != 2 {
				t.Fatalf("got %d entries, want 2", len(history))
			}
			if history[1].ID != got.ID {
				t.Errorf("last entry = %s, want the returned %s", history[1].ID, got.ID)
			}
		})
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
		"lowercase":         {"1.00", "usd", domain.ErrInvalidCurrency},
		"not a number":      {"abc", "USD", domain.ErrInvalidMoney},
		"too many decimals": {"1.2345678", "USD", domain.ErrInvalidMoney},
		"thousands comma":   {"1,000.00", "USD", domain.ErrInvalidMoney},
		// A missing currency leaves nothing to split on, so it fails as
		// malformed money rather than as a bad currency code.
		"empty currency": {"1.00", "", domain.ErrInvalidMoney},
		"empty amount":   {"", "USD", domain.ErrInvalidMoney},
		"overflow":       {"9223372036854.775807", "USD", domain.ErrOverflow},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			s := newService()
			account := openTestAccount(t, s, "100.00 USD")

			if _, err := s.Deposit(account.ID, tt.amount, tt.currency); !errors.Is(err, tt.want) {
				t.Fatalf("Deposit(%q, %q) error = %v, want %v", tt.amount, tt.currency, err, tt.want)
			}
			// A rejected deposit must leave no trace: no entry, same balance.
			if balance := balanceOf(t, s, account.ID); balance != "100.00 USD" {
				t.Errorf("balance = %s, want 100.00 USD", balance)
			}
			if history, _ := s.History(account.ID); len(history) != 1 {
				t.Errorf("got %d entries, want 1", len(history))
			}
		})
	}
}

func TestDepositUnknownAccount(t *testing.T) {
	s := newService()
	if _, err := s.Deposit("nope", "1.00", "USD"); !errors.Is(err, domain.ErrAccountNotFound) {
		t.Errorf("Deposit error = %v, want ErrAccountNotFound", err)
	}
}

func TestHistoryIsAppendOnlyAndOrdered(t *testing.T) {
	s := newService()
	account := openTestAccount(t, s, "10.00 USD")
	for _, amount := range []string{"1.00", "2.00", "3.00"} {
		if _, err := s.Deposit(account.ID, amount, "USD"); err != nil {
			t.Fatalf("Deposit: %v", err)
		}
	}

	history, _ := s.History(account.ID)
	want := []string{"10.00 USD", "1.00 USD", "2.00 USD", "3.00 USD"}
	if len(history) != len(want) {
		t.Fatalf("got %d entries, want %d", len(history), len(want))
	}
	ids := make([]string, len(history))
	for i, entry := range history {
		if got := entry.Amount.String(); got != want[i] {
			t.Errorf("entry %d = %s, want %s", i, got, want[i])
		}
		if _, err := uuid.Parse(entry.ID); err != nil {
			t.Errorf("entry id %q is not a uuid: %v", entry.ID, err)
		}
		ids[i] = entry.ID
	}
	// UUIDv7 entry ids sort into the order the entries were written.
	if !slices.IsSorted(ids) {
		t.Errorf("entry ids not in creation order: %v", ids)
	}
}

// Without the balance read and the append sharing one lock, concurrent
// deposits would see stale balances.
func TestDepositConcurrent(t *testing.T) {
	s := newService()
	account := openTestAccount(t, s, "0.00 USD")

	const n = 200
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.Deposit(account.ID, "1.00", "USD"); err != nil {
				t.Errorf("Deposit: %v", err)
			}
		}()
	}
	wg.Wait()

	if balance := balanceOf(t, s, account.ID); balance != "200.00 USD" {
		t.Errorf("balance = %s, want 200.00 USD", balance)
	}
	history, _ := s.History(account.ID)
	if len(history) != n+1 { // n deposits plus the opening entry
		t.Errorf("got %d entries, want %d", len(history), n+1)
	}
}

func TestOpenAccountConcurrent(t *testing.T) {
	repo := infrastructure.NewInMemoryAccountRepo()
	s := NewBankingService(repo, domain.AccountFactory{})

	const n = 200
	var wg sync.WaitGroup
	ids := make([]string, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			account, err := s.OpenAccount("alice", money(t, "1.00 USD"))
			if err != nil {
				t.Errorf("OpenAccount: %v", err)
				return
			}
			ids[i] = account.ID
		}()
	}
	wg.Wait()

	seen := map[string]bool{}
	for _, id := range ids {
		if id == "" {
			t.Fatal("an account was never opened")
		}
		if seen[id] {
			t.Fatalf("duplicate id %q across concurrent opens", id)
		}
		seen[id] = true
		if _, err := repo.Get(id); err != nil {
			t.Errorf("Get(%s): %v", id, err)
		}
	}
}

func TestDefaultFactoryGeneratesSortableUUIDv7(t *testing.T) {
	s := NewBankingService(infrastructure.NewInMemoryAccountRepo(), domain.AccountFactory{})

	// Tight loop on purpose: many of these land in the same millisecond, which
	// is where a v7 implementation without a monotonic counter stops sorting.
	const n = 1000
	ids := make([]string, 0, n)
	seen := map[string]bool{}
	for range n {
		account, err := s.OpenAccount("alice", money(t, "1.00 USD"))
		if err != nil {
			t.Fatalf("OpenAccount: %v", err)
		}
		u, err := uuid.Parse(account.ID)
		if err != nil {
			t.Fatalf("id %q is not a uuid: %v", account.ID, err)
		}
		if got := u.Version(); got != 7 {
			t.Fatalf("id %q is uuid version %v, want 7", account.ID, got)
		}
		if seen[account.ID] {
			t.Fatalf("duplicate id %q", account.ID)
		}
		seen[account.ID] = true
		ids = append(ids, account.ID)
	}

	if !slices.IsSorted(ids) {
		t.Error("ids not in creation order")
	}
}

func TestBalance(t *testing.T) {
	s := newService()
	account := openTestAccount(t, s, "10.00 USD")

	// The balance must track every entry as it lands, not just the last one.
	want := []string{"10.00 USD", "11.00 USD", "13.50 USD", "13.500001 USD"}
	if got := balanceOf(t, s, account.ID); got != want[0] {
		t.Errorf("opening balance = %s, want %s", got, want[0])
	}
	for i, amount := range []string{"1.00", "2.50", "0.000001"} {
		if _, err := s.Deposit(account.ID, amount, "USD"); err != nil {
			t.Fatalf("Deposit(%q): %v", amount, err)
		}
		if got := balanceOf(t, s, account.ID); got != want[i+1] {
			t.Errorf("after depositing %s: balance = %s, want %s", amount, got, want[i+1])
		}
	}
}

func TestBalanceIsRepeatable(t *testing.T) {
	s := newService()
	account := openTestAccount(t, s, "10.00 USD")

	first := balanceOf(t, s, account.ID)
	for range 3 {
		if got := balanceOf(t, s, account.ID); got != first {
			t.Errorf("balance = %s, want %s on every read", got, first)
		}
	}
}

func TestBalanceUnknownAccount(t *testing.T) {
	s := newService()
	if _, err := s.Balance("nope"); !errors.Is(err, domain.ErrAccountNotFound) {
		t.Errorf("Balance error = %v, want ErrAccountNotFound", err)
	}
}

func TestBalanceMatchesHistory(t *testing.T) {
	s := newService()
	account := openTestAccount(t, s, "10.00 USD")
	for _, amount := range []string{"1.00", "2.50", "0.25"} {
		if _, err := s.Deposit(account.ID, amount, "USD"); err != nil {
			t.Fatalf("Deposit: %v", err)
		}
	}

	// The reported balance must be exactly what the ledger adds up to: if these
	// two ever disagree, the history has stopped explaining the balance.
	history, err := s.History(account.ID)
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	sum, err := domain.Account{ID: account.ID, Owner: account.Owner, Currency: account.Currency}.Balance(history)
	if err != nil {
		t.Fatalf("folding history: %v", err)
	}
	if got := balanceOf(t, s, account.ID); got != sum.String() {
		t.Errorf("Balance = %s, but the ledger sums to %s", got, sum)
	}
}

// Concurrent readers and writers must not race, and a reader must never catch
// a balance that includes only part of an entry.
func TestBalanceConcurrentWithDeposits(t *testing.T) {
	s := newService()
	account := openTestAccount(t, s, "0.00 USD")

	const n = 100
	var wg sync.WaitGroup
	for range n {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if _, err := s.Deposit(account.ID, "1.00", "USD"); err != nil {
				t.Errorf("Deposit: %v", err)
			}
		}()
		go func() {
			defer wg.Done()
			balance, err := s.Balance(account.ID)
			if err != nil {
				t.Errorf("Balance: %v", err)
				return
			}
			// Whatever it catches must be a whole number of deposits.
			if balance.Amount()%1_000_000 != 0 {
				t.Errorf("balance %s is not a whole number of deposits", balance)
			}
		}()
	}
	wg.Wait()

	if got := balanceOf(t, s, account.ID); got != "100.00 USD" {
		t.Errorf("final balance = %s, want 100.00 USD", got)
	}
}

func TestWithdraw(t *testing.T) {
	tests := map[string]struct {
		opening, amount, currency, want string
	}{
		"part of the balance": {"100.00 USD", "30.00", "USD", "70.00 USD"},
		"the whole balance":   {"100.00 USD", "100.00", "USD", "0.00 USD"},
		"no decimal point":    {"100.00 USD", "50", "USD", "50.00 USD"},
		"sub-cent":            {"1.00 USD", "0.000001", "USD", "0.999999 USD"},
		"non-USD currency":    {"1000.00 IDR", "250.00", "IDR", "750.00 IDR"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			s := newService()
			account := openTestAccount(t, s, tt.opening)

			got, err := s.Withdraw(account.ID, tt.amount, tt.currency)
			if err != nil {
				t.Fatalf("Withdraw(%q, %q): %v", tt.amount, tt.currency, err)
			}
			if got.Amount.Amount() >= 0 {
				t.Errorf("entry amount = %s, want a negative movement", got.Amount)
			}
			if balance := balanceOf(t, s, account.ID); balance != tt.want {
				t.Errorf("balance = %s, want %s", balance, tt.want)
			}
			history, _ := s.History(account.ID)
			if len(history) != 2 {
				t.Fatalf("got %d entries, want 2", len(history))
			}
			if history[1].ID != got.ID {
				t.Errorf("last entry = %s, want the returned %s", history[1].ID, got.ID)
			}
		})
	}
}

func TestWithdrawRejects(t *testing.T) {
	tests := map[string]struct {
		amount, currency string
		want             error
	}{
		"one unit too much": {"100.000001", "USD", domain.ErrInsufficientFunds},
		"far too much":      {"1000.00", "USD", domain.ErrInsufficientFunds},
		"zero":              {"0.00", "USD", domain.ErrInvalidAmount},
		"negative":          {"-1.00", "USD", domain.ErrInvalidAmount},
		"currency mismatch": {"1.00", "EUR", domain.ErrCurrencyMismatch},
		"unknown currency":  {"1.00", "ABC", domain.ErrInvalidCurrency},
		"not a number":      {"abc", "USD", domain.ErrInvalidMoney},
		"empty amount":      {"", "USD", domain.ErrInvalidMoney},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			s := newService()
			account := openTestAccount(t, s, "100.00 USD")

			if _, err := s.Withdraw(account.ID, tt.amount, tt.currency); !errors.Is(err, tt.want) {
				t.Fatalf("Withdraw(%q, %q) error = %v, want %v", tt.amount, tt.currency, err, tt.want)
			}
			// A refused withdrawal must leave no trace: no entry, same balance.
			if balance := balanceOf(t, s, account.ID); balance != "100.00 USD" {
				t.Errorf("balance = %s, want 100.00 USD", balance)
			}
			if history, _ := s.History(account.ID); len(history) != 1 {
				t.Errorf("got %d entries, want 1", len(history))
			}
		})
	}
}

func TestWithdrawUnknownAccount(t *testing.T) {
	s := newService()
	if _, err := s.Withdraw("nope", "1.00", "USD"); !errors.Is(err, domain.ErrAccountNotFound) {
		t.Errorf("Withdraw error = %v, want ErrAccountNotFound", err)
	}
}

func TestWithdrawThenDeposit(t *testing.T) {
	s := newService()
	account := openTestAccount(t, s, "100.00 USD")

	// Emptying the account must not close it off to further use.
	if _, err := s.Withdraw(account.ID, "100.00", "USD"); err != nil {
		t.Fatalf("Withdraw: %v", err)
	}
	if _, err := s.Withdraw(account.ID, "0.000001", "USD"); !errors.Is(err, domain.ErrInsufficientFunds) {
		t.Errorf("withdrawing from an empty account: %v, want ErrInsufficientFunds", err)
	}
	if _, err := s.Deposit(account.ID, "5.00", "USD"); err != nil {
		t.Fatalf("Deposit: %v", err)
	}
	if balance := balanceOf(t, s, account.ID); balance != "5.00 USD" {
		t.Errorf("balance = %s, want 5.00 USD", balance)
	}
	if _, err := s.Withdraw(account.ID, "5.00", "USD"); err != nil {
		t.Fatalf("Withdraw after deposit: %v", err)
	}
}

// The guard against overdrawing only holds if the balance is read and the
// entry recorded under one lock. If the check moved outside Append, every
// withdrawal here would see the full opening balance and all 200 would succeed.
func TestWithdrawConcurrentCannotOverdraw(t *testing.T) {
	s := newService()
	account := openTestAccount(t, s, "100.00 USD")

	const attempts = 200 // twice what the balance can cover
	var wg sync.WaitGroup
	var mu sync.Mutex
	var succeeded, refused int

	for range attempts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.Withdraw(account.ID, "1.00", "USD")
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

	if succeeded != 100 {
		t.Errorf("%d withdrawals succeeded, want exactly 100", succeeded)
	}
	if refused != attempts-100 {
		t.Errorf("%d withdrawals refused, want %d", refused, attempts-100)
	}
	balance, err := s.Balance(account.ID)
	if err != nil {
		t.Fatalf("Balance: %v", err)
	}
	if balance.Amount() < 0 {
		t.Errorf("account overdrawn: %s", balance)
	}
	if balance.String() != "0.00 USD" {
		t.Errorf("balance = %s, want 0.00 USD", balance)
	}
	if history, _ := s.History(account.ID); len(history) != succeeded+1 {
		t.Errorf("got %d entries, want %d (successes plus the opening)", len(history), succeeded+1)
	}
}

// Deposits and withdrawals racing each other must still leave the ledger and
// the balance agreeing, and must never dip below zero along the way.
func TestWithdrawConcurrentWithDeposits(t *testing.T) {
	s := newService()
	account := openTestAccount(t, s, "100.00 USD")

	const n = 100
	var wg sync.WaitGroup
	for range n {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if _, err := s.Deposit(account.ID, "1.00", "USD"); err != nil {
				t.Errorf("Deposit: %v", err)
			}
		}()
		go func() {
			defer wg.Done()
			if _, err := s.Withdraw(account.ID, "1.00", "USD"); err != nil && !errors.Is(err, domain.ErrInsufficientFunds) {
				t.Errorf("Withdraw: %v", err)
			}
		}()
	}
	wg.Wait()

	history, err := s.History(account.ID)
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	sum, err := domain.Account{ID: account.ID, Owner: account.Owner, Currency: account.Currency}.Balance(history)
	if err != nil {
		t.Fatalf("folding history: %v", err)
	}
	balance, _ := s.Balance(account.ID)
	if balance.String() != sum.String() {
		t.Errorf("balance %s disagrees with the ledger sum %s", balance, sum)
	}
	if balance.Amount() < 0 {
		t.Errorf("account overdrawn: %s", balance)
	}
}

func openTwo(t *testing.T, s *BankingService, a, b string) (domain.Account, domain.Account) {
	t.Helper()
	from := openTestAccount(t, s, a)
	to, err := s.OpenAccount("bob", money(t, b))
	if err != nil {
		t.Fatalf("OpenAccount: %v", err)
	}
	return from, to
}

func TestTransfer(t *testing.T) {
	s := newService()
	from, to := openTwo(t, s, "100.00 USD", "10.00 USD")

	transfer, err := s.Transfer(from.ID, to.ID, "30.00", "USD")
	if err != nil {
		t.Fatalf("Transfer: %v", err)
	}
	if transfer.Status != domain.TransferSettled {
		t.Errorf("status = %s, want %s", transfer.Status, domain.TransferSettled)
	}
	if got := balanceOf(t, s, from.ID); got != "70.00 USD" {
		t.Errorf("sender balance = %s, want 70.00 USD", got)
	}
	if got := balanceOf(t, s, to.ID); got != "40.00 USD" {
		t.Errorf("recipient balance = %s, want 40.00 USD", got)
	}

	// Both ledgers must carry a leg, stamped with the same transfer.
	fromHistory, _ := s.History(from.ID)
	toHistory, _ := s.History(to.ID)
	debit, credit := fromHistory[len(fromHistory)-1], toHistory[len(toHistory)-1]
	if debit.Amount.String() != "-30.00 USD" {
		t.Errorf("debit = %s, want -30.00 USD", debit.Amount)
	}
	if credit.Amount.String() != "30.00 USD" {
		t.Errorf("credit = %s, want 30.00 USD", credit.Amount)
	}
	if debit.TransferID != transfer.ID || credit.TransferID != transfer.ID {
		t.Errorf("legs stamped %s and %s, want both %s", debit.TransferID, credit.TransferID, transfer.ID)
	}
	if err := domain.LegsSumToZero([]domain.Entry{debit, credit}); err != nil {
		t.Errorf("legs do not cancel: %v", err)
	}

	stored, err := s.GetTransfer(transfer.ID)
	if err != nil {
		t.Fatalf("GetTransfer: %v", err)
	}
	if stored != transfer {
		t.Errorf("stored transfer = %+v, want %+v", stored, transfer)
	}
}

func TestTransferWholeBalance(t *testing.T) {
	s := newService()
	from, to := openTwo(t, s, "100.00 USD", "0.00 USD")

	if _, err := s.Transfer(from.ID, to.ID, "100.00", "USD"); err != nil {
		t.Fatalf("Transfer: %v", err)
	}
	if got := balanceOf(t, s, from.ID); got != "0.00 USD" {
		t.Errorf("sender balance = %s, want 0.00 USD", got)
	}
	if got := balanceOf(t, s, to.ID); got != "100.00 USD" {
		t.Errorf("recipient balance = %s, want 100.00 USD", got)
	}
}

func TestTransferRejects(t *testing.T) {
	tests := map[string]struct {
		amount, currency string
		want             error
	}{
		"more than the balance": {"100.000001", "USD", domain.ErrInsufficientFunds},
		"far too much":          {"1000.00", "USD", domain.ErrInsufficientFunds},
		"zero":                  {"0.00", "USD", domain.ErrInvalidAmount},
		"negative":              {"-1.00", "USD", domain.ErrInvalidAmount},
		"foreign currency":      {"1.00", "EUR", domain.ErrCurrencyMismatch},
		"not a number":          {"abc", "USD", domain.ErrInvalidMoney},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			s := newService()
			from, to := openTwo(t, s, "100.00 USD", "10.00 USD")

			if _, err := s.Transfer(from.ID, to.ID, tt.amount, tt.currency); !errors.Is(err, tt.want) {
				t.Fatalf("Transfer error = %v, want %v", err, tt.want)
			}
			// A refused transfer must leave both sides exactly as they were.
			if got := balanceOf(t, s, from.ID); got != "100.00 USD" {
				t.Errorf("sender balance = %s, want 100.00 USD", got)
			}
			if got := balanceOf(t, s, to.ID); got != "10.00 USD" {
				t.Errorf("recipient balance = %s, want 10.00 USD", got)
			}
			for _, id := range []string{from.ID, to.ID} {
				if history, _ := s.History(id); len(history) != 1 {
					t.Errorf("account %s has %d entries, want 1", id, len(history))
				}
			}
		})
	}
}

func TestTransferToSameAccount(t *testing.T) {
	s := newService()
	account := openTestAccount(t, s, "100.00 USD")

	if _, err := s.Transfer(account.ID, account.ID, "10.00", "USD"); !errors.Is(err, domain.ErrInvalidTransfer) {
		t.Errorf("error = %v, want ErrInvalidTransfer", err)
	}
	if got := balanceOf(t, s, account.ID); got != "100.00 USD" {
		t.Errorf("balance = %s, want 100.00 USD", got)
	}
}

func TestTransferBetweenCurrencies(t *testing.T) {
	s := newService()
	usd := openTestAccount(t, s, "100.00 USD")
	idr, err := s.OpenAccount("bob", money(t, "1000.00 IDR"))
	if err != nil {
		t.Fatalf("OpenAccount: %v", err)
	}

	// Cross-currency needs a conversion step, which this does not do.
	if _, err := s.Transfer(usd.ID, idr.ID, "10.00", "USD"); !errors.Is(err, domain.ErrCurrencyMismatch) {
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
	s := newService()
	account := openTestAccount(t, s, "100.00 USD")

	for name, ids := range map[string][2]string{
		"unknown sender":    {"nope", account.ID},
		"unknown recipient": {account.ID, "nope"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := s.Transfer(ids[0], ids[1], "1.00", "USD"); !errors.Is(err, domain.ErrAccountNotFound) {
				t.Errorf("error = %v, want ErrAccountNotFound", err)
			}
			if got := balanceOf(t, s, account.ID); got != "100.00 USD" {
				t.Errorf("balance = %s, want 100.00 USD", got)
			}
		})
	}
}

// Transfers running in both directions at once must never create or destroy
// money, and must never overdraw either side.
func TestTransferConcurrentConservesMoney(t *testing.T) {
	s := newService()
	a, b := openTwo(t, s, "100.00 USD", "100.00 USD")

	const n = 200
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			from, to := a.ID, b.ID
			if i%2 == 1 { // half the transfers run the other way
				from, to = b.ID, a.ID
			}
			_, err := s.Transfer(from, to, "1.00", "USD")
			if err != nil && !errors.Is(err, domain.ErrInsufficientFunds) {
				t.Errorf("Transfer: %v", err)
			}
		}()
	}
	wg.Wait()

	balanceA, err := s.Balance(a.ID)
	if err != nil {
		t.Fatalf("Balance: %v", err)
	}
	balanceB, err := s.Balance(b.ID)
	if err != nil {
		t.Fatalf("Balance: %v", err)
	}
	total, err := balanceA.Add(balanceB)
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if total.String() != "200.00 USD" {
		t.Errorf("the two accounts hold %s between them, want 200.00 USD", total)
	}
	if balanceA.Amount() < 0 || balanceB.Amount() < 0 {
		t.Errorf("an account is overdrawn: %s and %s", balanceA, balanceB)
	}
}

// Every transfer's legs must cancel out, so the whole ledger nets to zero
// movement across accounts. This is the reconciliation invariant.
func TestTransferLegsAlwaysCancel(t *testing.T) {
	s := newService()
	a, b := openTwo(t, s, "100.00 USD", "100.00 USD")

	const n = 50
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			from, to := a.ID, b.ID
			if i%2 == 1 {
				from, to = b.ID, a.ID
			}
			if _, err := s.Transfer(from, to, "1.00", "USD"); err != nil && !errors.Is(err, domain.ErrInsufficientFunds) {
				t.Errorf("Transfer: %v", err)
			}
		}()
	}
	wg.Wait()

	// Group every entry in both ledgers by transfer and check each group nets
	// to nothing. A half-recorded transfer shows up here as a stray leg.
	legs := map[string][]domain.Entry{}
	for _, id := range []string{a.ID, b.ID} {
		history, err := s.History(id)
		if err != nil {
			t.Fatalf("History: %v", err)
		}
		for _, entry := range history {
			if entry.TransferID != "" {
				legs[entry.TransferID] = append(legs[entry.TransferID], entry)
			}
		}
	}
	if len(legs) == 0 {
		t.Fatal("no transfers were recorded")
	}
	for transferID, entries := range legs {
		if err := domain.LegsSumToZero(entries); err != nil {
			t.Errorf("transfer %s: %v", transferID, err)
		}
		if _, err := s.GetTransfer(transferID); err != nil {
			t.Errorf("transfer %s has entries but no record: %v", transferID, err)
		}
	}
}
