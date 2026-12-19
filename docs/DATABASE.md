# Database Design, DDL & Multi-Tenant RLS Guide (DATABASE.md)

Panduan resmi skema PostgreSQL 16 untuk seluruh microservices. AI Agent WAJIB merujuk ke nama tabel dan kolom di dokumen ini agar tidak mengarang skema.

---

## 1. Standar Konvensi Database
1. **Primary Key:** Selalu gunakan `UUID` (`gen_random_uuid()` atau UUIDv7 yang di-generate di aplikasi Go agar indeks B-Tree terurut).
2. **Nominal Uang:** Selalu gunakan `BIGINT` (merepresentasikan Rupiah penuh, misal `50000` = Rp 50.000). Dilarang menggunakan `FLOAT`/`DOUBLE PRECISION`.
3. **Timestamp:** Selalu gunakan `TIMESTAMPTZ` (disimpan dalam UTC, konversi ke `Asia/Jakarta` / timezone masjid di layer presentasi).
4. **Penamaan:** `snake_case`, nama tabel plural (`journal_entries`, `accounts`, `funds`).

---

## 2. Implementasi Multi-Tenant Row-Level Security (RLS)

Setiap database service memiliki role aplikasi non-superuser bernama `app_user` (ingat: superuser di PostgreSQL membypass RLS, sehingga aplikasi Go **HARUS** terhubung menggunakan `app_user`, bukan `postgres`).

### Pola Aktivasi RLS pada Setiap Tabel
```sql
-- Contoh penerapan pada tabel journal_entries
ALTER TABLE journal_entries ENABLE ROW LEVEL SECURITY;
ALTER TABLE journal_entries FORCE ROW LEVEL SECURITY;

CREATE POLICY tenant_isolation_policy ON journal_entries
    USING (tenant_id = current_setting('app.current_tenant', true)::uuid)
    WITH CHECK (tenant_id = current_setting('app.current_tenant', true)::uuid);
```

### Pola Eksekusi di Golang (`pgx/v5`)
Setiap transaksi wajib membungkus eksekusi dengan `TxManager`:
```go
func (m *TxManager) WithTenantTx(ctx context.Context, fn func(pgx.Tx) error) error {
    tenantID, ok := tenantctx.FromContext(ctx)
    if !ok || tenantID == uuid.Nil {
        return ErrMissingTenantContext
    }

    tx, err := m.pool.Begin(ctx)
    if err != nil {
        return err
    }
    defer tx.Rollback(ctx)

    // SET LOCAL hanya berlaku di dalam transaksi ini (aman untuk connection pooling)
    if _, err := tx.Exec(ctx, "SELECT set_config('app.current_tenant', $1, true)", tenantID.String()); err != nil {
        return err
    }

    if err := fn(tx); err != nil {
        return err
    }
    return tx.Commit(ctx)
}
```

---

## 3. Core DDL: `ledger_db`

```sql
CREATE TABLE funds (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    code VARCHAR(20) NOT NULL,
    name VARCHAR(120) NOT NULL,
    restriction_type VARCHAR(20) NOT NULL CHECK (restriction_type IN ('UNRESTRICTED', 'RESTRICTED')),
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (tenant_id, code)
);

CREATE TABLE accounts (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    fund_id UUID REFERENCES funds(id),
    parent_id UUID REFERENCES accounts(id),
    code VARCHAR(20) NOT NULL,
    name VARCHAR(150) NOT NULL,
    account_type VARCHAR(20) NOT NULL CHECK (account_type IN ('ASSET', 'LIABILITY', 'NET_ASSET', 'REVENUE', 'EXPENSE')),
    normal_balance VARCHAR(10) NOT NULL CHECK (normal_balance IN ('DEBIT', 'CREDIT')),
    is_system BOOLEAN NOT NULL DEFAULT FALSE,
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (tenant_id, code)
);

CREATE TABLE journal_entries (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    entry_number VARCHAR(50) NOT NULL,
    idempotency_key VARCHAR(128) NOT NULL,
    transaction_date DATE NOT NULL,
    description TEXT NOT NULL,
    source_type VARCHAR(20) NOT NULL CHECK (source_type IN ('MANUAL', 'DONATION', 'REVERSAL', 'CLOSING')),
    source_id UUID,
    status VARCHAR(20) NOT NULL CHECK (status IN ('DRAFT', 'PENDING_APPROVAL', 'POSTED', 'REJECTED')),
    receipt_url TEXT,
    reversed_entry_id UUID REFERENCES journal_entries(id),
    created_by UUID NOT NULL,
    approved_by UUID,
    posted_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (tenant_id, entry_number),
    UNIQUE (tenant_id, idempotency_key)
);

CREATE TABLE journal_lines (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    journal_entry_id UUID NOT NULL REFERENCES journal_entries(id),
    account_id UUID NOT NULL REFERENCES accounts(id),
    fund_id UUID NOT NULL REFERENCES funds(id),
    debit BIGINT NOT NULL DEFAULT 0 CHECK (debit >= 0),
    credit BIGINT NOT NULL DEFAULT 0 CHECK (credit >= 0),
    memo TEXT,
    CHECK ((debit > 0 AND credit = 0) OR (credit > 0 AND debit = 0))
);

-- Trigger untuk mencegah UPDATE/DELETE pada journal_entries yang sudah POSTED
CREATE OR REPLACE FUNCTION prevent_posted_journal_mutation()
RETURNS TRIGGER AS $$
BEGIN
    IF OLD.status = 'POSTED' THEN
        RAISE EXCEPTION 'Immutable ledger violation: POSTED journal entry cannot be modified or deleted';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER trg_prevent_posted_journal_mutation
BEFORE UPDATE OR DELETE ON journal_entries
FOR EACH ROW EXECUTE FUNCTION prevent_posted_journal_mutation();
```

---

## 4. Strategi Indexing
- Selalu letakkan `tenant_id` sebagai kolom pertama pada composite index:
  - `CREATE INDEX idx_journal_entries_tenant_date ON journal_entries (tenant_id, transaction_date DESC) WHERE status = 'POSTED';`
  - `CREATE INDEX idx_journal_lines_tenant_account ON journal_lines (tenant_id, account_id, fund_id);`
  - `CREATE INDEX idx_donations_tenant_status ON donations (tenant_id, status, created_at DESC);`
