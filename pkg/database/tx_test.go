package database_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/masjidfin/backend/pkg/database"
	"github.com/masjidfin/backend/pkg/tenantctx"
)

type panicBeginner struct{}

func (panicBeginner) BeginTx(_ context.Context, _ pgx.TxOptions) (pgx.Tx, error) {
	panic("BeginTx must not be called when tenant_id is missing")
}

func TestWithTenantTxRejectsMissingTenantContext(t *testing.T) {
	txMgr := database.NewTxManager(panicBeginner{})

	tests := []struct {
		name string
		ctx  context.Context
	}{
		{name: "empty context", ctx: context.Background()},
		{name: "uuid.Nil tenant", ctx: tenantctx.WithTenantID(context.Background(), uuid.Nil)},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := txMgr.WithTenantTx(tc.ctx, func(_ context.Context, _ pgx.Tx) error {
				t.Fatal("callback must not execute without valid tenant_id")
				return nil
			})
			if !errors.Is(err, database.ErrMissingTenantContext) {
				t.Fatalf("WithTenantTx() error = %v, want %v", err, database.ErrMissingTenantContext)
			}

			err = txMgr.WithTenantReadTx(tc.ctx, func(_ context.Context, _ pgx.Tx) error {
				t.Fatal("callback must not execute without valid tenant_id")
				return nil
			})
			if !errors.Is(err, database.ErrMissingTenantContext) {
				t.Fatalf("WithTenantReadTx() error = %v, want %v", err, database.ErrMissingTenantContext)
			}
		})
	}
}

func TestNewPoolRejectsEmptyDSN(t *testing.T) {
	_, err := database.NewPool(context.Background(), database.Config{})
	if err == nil {
		t.Fatal("expected error for empty DSN, got nil")
	}
}
