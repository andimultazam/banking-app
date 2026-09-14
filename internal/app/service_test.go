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
var _ AccountRepository = (*infrastructure.InMemoryAccountRepo)(nil)
var _ AccountFactory = domain.AccountFactory{}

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

func TestOpenAccount(t *testing.T) {
	repo := infrastructure.NewInMemoryAccountRepo()
	s := NewBankingService(repo, seqAccFactory())

	got, err := s.OpenAccount("alice", money(t, "100.00 USD"))
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	if got.ID != "acc-1" || got.Owner != "alice" || got.Balance.String() != "100.00 USD" {
		t.Errorf("CreateAccount = %+v", got)
	}

	// It must actually be persisted, not just returned.
	stored, err := repo.Get(got.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if stored != got {
		t.Errorf("stored = %+v, want %+v", stored, got)
	}
}

func TestOpenAccountAssignsDistinctIDs(t *testing.T) {
	s := newService()
	a, err := s.OpenAccount("alice", money(t, "1.00 USD"))
	if err != nil {
		t.Fatalf("OpenAccount: %v", err)
	}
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
	if _, err := s.OpenAccount("alice", money(t, "0.00 USD")); err != nil {
		t.Errorf("zero opening balance rejected: %v", err)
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

func (r stubRepo) Create(domain.Account) error { return r.err }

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

func TestDefaultFactoryGeneratesSortableUUIDv7(t *testing.T) {
	s := NewBankingService(infrastructure.NewInMemoryAccountRepo(), domain.AccountFactory{})

	// Tight loop on purpose: many of these land in the same millisecond, which
	// is where a v7 implementation without a monotonic counter stops sorting.
	const n = 1000
	ids := make([]string, 0, n)
	seen := map[string]bool{}
	for range n {
		acc, err := s.OpenAccount("alice", money(t, "1.00 USD"))
		if err != nil {
			t.Fatalf("OpenAccount: %v", err)
		}
		u, err := uuid.Parse(acc.ID)
		if err != nil {
			t.Fatalf("id %q is not a uuid: %v", acc.ID, err)
		}
		if got := u.Version(); got != 7 {
			t.Fatalf("id %q is uuid version %v, want 7", acc.ID, got)
		}
		if seen[acc.ID] {
			t.Fatalf("duplicate id %q", acc.ID)
		}
		seen[acc.ID] = true
		ids = append(ids, acc.ID)
	}

	if !slices.IsSorted(ids) {
		for i := 1; i < len(ids); i++ {
			if ids[i-1] > ids[i] {
				t.Fatalf("ids not in creation order: %s came before %s", ids[i-1], ids[i])
			}
		}
	}
}

// Concurrent opens must not collide or race: uuid.NewV7 keeps its monotonic
// counter under a package-level mutex, so this also guards the -race build.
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
			acc, err := s.OpenAccount("alice", money(t, "1.00 USD"))
			if err != nil {
				t.Errorf("OpenAccount: %v", err)
				return
			}
			ids[i] = acc.ID
		}()
	}
	wg.Wait()

	seen := map[string]bool{}
	for _, id := range ids {
		if id == "" {
			t.Fatal("an account was never created")
		}
		if seen[id] {
			t.Fatalf("duplicate id %q across concurrent creates", id)
		}
		seen[id] = true
		if _, err := repo.Get(id); err != nil {
			t.Errorf("Get(%s): %v", id, err)
		}
	}
}

func openTestAccount(t *testing.T, s *BankingService, balance string) domain.Account {
	t.Helper()
	account, err := s.OpenAccount("alice", money(t, balance))
	if err != nil {
		t.Fatalf("OpenAccount: %v", err)
	}
	return account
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
			repo := infrastructure.NewInMemoryAccountRepo()
			s := NewBankingService(repo, seqAccFactory())
			account := openTestAccount(t, s, tt.opening)

			got, err := s.Deposit(account.ID, tt.amount, tt.currency)
			if err != nil {
				t.Fatalf("Deposit(%q, %q): %v", tt.amount, tt.currency, err)
			}
			if got.Balance.String() != tt.want {
				t.Errorf("returned balance = %s, want %s", got.Balance, tt.want)
			}
			// assert in-memory store
			stored, err := repo.Get(account.ID)
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			if stored.Balance.String() != tt.want {
				t.Errorf("stored balance = %s, want %s", stored.Balance, tt.want)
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
			repo := infrastructure.NewInMemoryAccountRepo()
			s := NewBankingService(repo, seqAccFactory())
			account := openTestAccount(t, s, "100.00 USD")

			if _, err := s.Deposit(account.ID, tt.amount, tt.currency); !errors.Is(err, tt.want) {
				t.Fatalf("Deposit(%q, %q) error = %v, want %v", tt.amount, tt.currency, err, tt.want)
			}
			// A rejected deposit must leave the balance untouched.
			stored, _ := repo.Get(account.ID)
			if stored.Balance.String() != "100.00 USD" {
				t.Errorf("balance = %s, want 100.00 USD", stored.Balance)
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

// Without the read-modify-write living inside Update, concurrent deposits
// overwrite each other and the final balance comes out short.
func TestDepositConcurrent(t *testing.T) {
	repo := infrastructure.NewInMemoryAccountRepo()
	s := NewBankingService(repo, seqAccFactory())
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

	stored, _ := repo.Get(account.ID)
	if stored.Balance.String() != "200.00 USD" {
		t.Errorf("balance = %s, want 200.00 USD", stored.Balance)
	}
}
