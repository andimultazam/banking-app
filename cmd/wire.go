//go:build wireinject

// This file is the input to wire, not part of any build: the wireinject tag
// keeps it out, and wire_gen.go generated from it is what actually compiles.
// Edit this file, then run `make wire`.

package main

import (
	"github.com/google/wire"

	"banking-app/internal/app"
	"banking-app/internal/domain"
	"banking-app/internal/infrastructure"
	"banking-app/internal/policy"
)

// ledgerSet binds the one store to both of the repository interfaces it
// satisfies. Binding them to the same provider is what guarantees the service
// cannot end up with two stores, which would put the balance check and the
// write it guards under different locks.
var ledgerSet = wire.NewSet(
	infrastructure.NewInMemoryLedgerStore,
	wire.Bind(new(domain.AccountRepository), new(*infrastructure.InMemoryLedgerStore)),
	wire.Bind(new(domain.TransactionRepository), new(*infrastructure.InMemoryLedgerStore)),
)

// feeSet binds the concrete registry to the interface the service declares.
var feeSet = wire.NewSet(
	policy.NewFeePolicyRegistry,
	wire.Bind(new(app.FeePolicyRegistry), new(*policy.DefaultFeePolicyRegistry)),
)

// initBank builds the service and everything under it.
//
// Anything needing a handle on the store itself would take a struct here
// instead, via wire.Struct.
func initBank() *app.BankingService {
	wire.Build(ledgerSet, feeSet, app.NewBankingService)
	return nil
}
