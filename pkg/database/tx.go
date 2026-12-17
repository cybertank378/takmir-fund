package database

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/masjidfin/backend/pkg/tenantctx"
)

// ErrMissingTenantContext is returned when a tenant-scoped transaction is attempted
// without a valid non-nil tenant_id in context.Context.
var ErrMissingTenantContext = errors.New("database: missing or invalid tenant_id in context")

// TxBeginner abstracts pgxpool.Pool transaction creation.
type TxBeginner interface {
	BeginTx(ctx context.Context, txOptions pgx.TxOptions) (pgx.Tx, error)
}

// TxManager manages PostgreSQL transactions with mandatory Row-Level Security (RLS)
// tenant context propagation via SET LOCAL (`set_config('app.current_tenant', $1, true)`).
type TxManager struct {
	pool TxBeginner
}

// NewTxManager creates a TxManager backed by a pgxpool.Pool (or any TxBeginner).
func NewTxManager(pool TxBeginner) *TxManager {
	return &TxManager{pool: pool}
}

// NewTxManagerFromPool is a convenience constructor for *pgxpool.Pool.
func NewTxManagerFromPool(pool *pgxpool.Pool) *TxManager {
	return &TxManager{pool: pool}
}

// WithTenantTx executes fn inside a read-write PostgreSQL transaction scoped to the
// tenant_id found in ctx. It executes `SELECT set_config('app.current_tenant', $1, true)`
// so PostgreSQL RLS policies isolate all queries in the transaction safely even behind
// PgBouncer in transaction pooling mode.
func (m *TxManager) WithTenantTx(ctx context.Context, fn func(ctx context.Context, tx pgx.Tx) error) error {
	return m.withTenantTxOptions(ctx, pgx.TxOptions{}, fn)
}

// WithTenantReadTx executes fn inside a read-only PostgreSQL transaction scoped to
// the tenant_id found in ctx.
func (m *TxManager) WithTenantReadTx(ctx context.Context, fn func(ctx context.Context, tx pgx.Tx) error) error {
	return m.withTenantTxOptions(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly}, fn)
}

func (m *TxManager) withTenantTxOptions(
	ctx context.Context,
	opts pgx.TxOptions,
	fn func(ctx context.Context, tx pgx.Tx) error,
) error {
	if m == nil || m.pool == nil {
		return errors.New("database: nil TxManager or pool")
	}

	tenantID, ok := tenantctx.TenantID(ctx)
	if !ok {
		return ErrMissingTenantContext
	}

	tx, err := m.pool.BeginTx(ctx, opts)
	if err != nil {
		return fmt.Errorf("database: begin tenant tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	if _, err := tx.Exec(ctx, "SELECT set_config('app.current_tenant', $1, true)", tenantID.String()); err != nil {
		return fmt.Errorf("database: set app.current_tenant: %w", err)
	}

	if err := fn(ctx, tx); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("database: commit tenant tx: %w", err)
	}
	return nil
}

// WithSystemTx executes fn inside a PostgreSQL transaction without setting app.current_tenant.
// Use ONLY for non-tenant-scoped system tasks (e.g., background outbox relay or schema health checks).
func (m *TxManager) WithSystemTx(ctx context.Context, fn func(ctx context.Context, tx pgx.Tx) error) error {
	if m == nil || m.pool == nil {
		return errors.New("database: nil TxManager or pool")
	}

	tx, err := m.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("database: begin system tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	if err := fn(ctx, tx); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("database: commit system tx: %w", err)
	}
	return nil
}
