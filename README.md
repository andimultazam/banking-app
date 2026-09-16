# banking-app

[![CI](https://github.com/andimultazam/banking-app/actions/workflows/ci.yml/badge.svg)](https://github.com/andimultazam/banking-app/actions/workflows/ci.yml)

A double-entry ledger with a terminal shell. Every movement of money is one
balanced transaction, so the books always net to zero.

Requires Go 1.25 or later. No setup, no database.

## Running it

```sh
make run
```

or directly:

```sh
go run ./cmd
```

You get a prompt. Type `help` for the command list, `quit` to leave.

```
banking-app. type help for commands, quit to exit.
> open alice USD
opened 01a0a582-0043-7343-b88b-5f2bdbe8b383 for alice in USD
> deposit alice 100.00 USD
alice: 100.00 USD
```

**The ledger lives in memory and is gone when the process exits.** That is also
why this is a shell rather than one-shot subcommands: `banking-app deposit ...`
would open a fresh, empty bank every time you ran it.

## Commands

| Command | What it does |
| --- | --- |
| `open <owner> <currency> [tier]` | Opens an empty account. Currency is an ISO 4217 code, uppercase. Tier is `STANDARD` (default), `PREMIUM` or `VIP`. |
| `deposit <account> <amount> <currency>` | Pays money in. |
| `withdraw <account> <amount> <currency>` | Takes money out, plus any fee. |
| `transfer <from> <to> <amount> <currency>` | Moves money between two accounts. |
| `balance <account>` | Prints the balance. |
| `history <account>` | Prints every transaction touching the account, oldest first. |
| `accounts` | Lists the accounts opened this session. |
| `help` | Prints the command list. |
| `quit` | Leaves. `exit` and end-of-input do the same. |

Accounts are numbered from 1000000, issued in sequence as they are opened, and
`open` prints the number. An account opened in this session can also be named
by its owner: `deposit alice 100.00 USD` works as well as
`deposit 1000000 100.00 USD`. The alias is a convenience of the shell and means
nothing to the ledger, so it is forgotten when the process exits.

Amounts are decimal strings and the currency is separate: `100.00 USD`, not
`$100`. Up to six decimal places are kept exactly, so `0.000001 USD` is a real
amount and nothing is rounded away behind your back.

## Withdrawal fees

What a withdrawal costs is decided per withdrawal, from the account's tier and
the amount. The tier selects a policy from the registry; the policy prices the
transaction.

| Tier | Charges |
| --- | --- |
| `STANDARD` | nothing up to 500.00, then 1.00 |
| `PREMIUM` | a flat 1.00 |
| `VIP` | nothing |

```
> open alice USD VIP
opened 01a0a582-… for alice in USD (VIP)
> deposit alice 1000.00 USD
alice: 1000.00 USD
> withdraw alice 600.00 USD
alice: 400.00 USD
```

The same withdrawal on `STANDARD` or `PREMIUM` leaves 399.00: the extra 1.00 is
the fee, debited in the same transaction and credited to fee revenue.

The schedule lives in `internal/policy`. A policy is a pure function of the
transaction it is handed, so adding one means adding a type and an entry in the
registry, with nothing to change above it.

## Running a script

The shell reads standard input, so a session can be piped in. Lines starting
with `#` and blank lines are ignored.

```sh
go run ./cmd <<'EOF'
open alice USD
open bob USD
deposit alice 100.00 USD
transfer alice bob 30.00 USD
accounts
EOF
```

```
opened 01a0a582-0043-7343-b88b-5f2bdbe8b383 for alice in USD
opened 01a0a582-0043-76ca-9496-de716b398d0f for bob in USD
alice: 100.00 USD
alice: 70.00 USD
bob: 30.00 USD
alice        01a0a582-0043-7343-b88b-5f2bdbe8b383   70.00 USD
bob          01a0a582-0043-76ca-9496-de716b398d0f   30.00 USD
```

A failed command prints an error and the script carries on, but the process
exits `1` if anything failed, so a broken script fails a build rather than
passing quietly.

## What it refuses

Errors print as `error: …` and nothing is recorded — a refused command leaves
every balance exactly as it was.

```
> withdraw alice 999.00 USD
error: insufficient funds: account 01a0a582-… would stand at -929.50 USD
> transfer alice alice 1.00 USD
error: invalid transaction: cannot transfer to the same account 01a0a582-…
> deposit alice 10.00 EUR
error: currency mismatch: account 01a0a582-… holds USD, leg is EUR
> transfer SYSTEM_CUSTOMER_DEPOSITS:USD alice 1000000.00 USD
error: invalid account: SYSTEM_CUSTOMER_DEPOSITS:USD is not a customer account
```

That last one matters. `SYSTEM_CUSTOMER_DEPOSITS` is one of the bank's own
accounts, the other side of every deposit and withdrawal. A transfer out of it
balances perfectly and would mint money from nothing, so the ledger's own
invariants do not catch it. Customer commands refuse to name a system account
at all.

There is no authentication. Anyone at the prompt can act on any account, so
this is a local tool, not a service.

## Development

```sh
make test    # go test ./...
make race    # go test -race ./...
make vet     # go vet ./...
make fmt     # gofmt -l -w .
make check   # vet + wire-check + race, run this before committing
```

`make check` is what CI runs

Layout:

```
cmd/                  the terminal shell, and all the wiring
internal/domain/      Money, Account, Transaction, and the rules
internal/app/         BankingService, which orchestrates them
internal/infrastructure/  the in-memory store
internal/policy/      fee policies
```
