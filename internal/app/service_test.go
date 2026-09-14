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

func TestCreateAccount(t *testing.T) {
	repo := infrastructure.NewInMemoryAccountRepo()
	s := NewBankingService(repo, seqAccFactory())

	got, err := s.CreateAccount("alice", money(t, "100.00 USD"))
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

func TestCreateAccountAssignsDistinctIDs(t *testing.T) {
	s := newService()
	a, err := s.CreateAccount("alice", money(t, "1.00 USD"))
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	b, err := s.CreateAccount("bob", money(t, "2.00 USD"))
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	if a.ID == b.ID {
		t.Errorf("both accounts got id %q", a.ID)
	}
}

func TestCreateAccountZeroOpeningBalance(t *testing.T) {
	s := newService()
	if _, err := s.CreateAccount("alice", money(t, "0.00 USD")); err != nil {
		t.Errorf("zero opening balance rejected: %v", err)
	}
}

func TestCreateAccountRejects(t *testing.T) {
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

			if _, err := s.CreateAccount(tt.owner, tt.opening); !errors.Is(err, domain.ErrInvalidAccount) {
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

func TestCreateAccountPropagatesRepoError(t *testing.T) {
	boom := errors.New("boom")
	s := NewBankingService(stubRepo{err: boom}, seqAccFactory())

	got, err := s.CreateAccount("alice", money(t, "1.00 USD"))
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
		acc, err := s.CreateAccount("alice", money(t, "1.00 USD"))
		if err != nil {
			t.Fatalf("CreateAccount: %v", err)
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
func TestCreateAccountConcurrent(t *testing.T) {
	repo := infrastructure.NewInMemoryAccountRepo()
	s := NewBankingService(repo, domain.AccountFactory{})

	const n = 200
	var wg sync.WaitGroup
	ids := make([]string, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			acc, err := s.CreateAccount("alice", money(t, "1.00 USD"))
			if err != nil {
				t.Errorf("CreateAccount: %v", err)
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
