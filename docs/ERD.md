# Entity Relationship Diagram (ERD)

Karena arsitektur menggunakan pola **Database per Service**, relasi antar-service direferensikan menggunakan UUID (*logical foreign key*), bukan *physical foreign key* lintas database. Setiap tabel di semua service memiliki kolom `tenant_id` untuk penegakan PostgreSQL Row-Level Security (RLS).

---

## 1. Domain: Tenant & IAM (`tenant_iam_db`)

```mermaid
erDiagram
    TENANTS ||--o{ TENANT_MEMBERS : has
    USERS ||--o{ TENANT_MEMBERS : belongs_to
    TENANTS ||--o{ SUBSCRIPTIONS : subscribes

    TENANTS {
        uuid id PK
        varchar name
        varchar slug UK "Subdomain masjid"
        varchar custom_domain UK
        text address
        varchar timezone "Default Asia/Jakarta"
        bigint approval_threshold "Batas nominal approval DKM"
        boolean public_transparency_enabled
        varchar status "ACTIVE, SUSPENDED"
        timestamptz created_at
    }

    USERS {
        uuid id PK
        varchar full_name
        varchar email UK
        varchar phone UK
        varchar password_hash
        boolean is_active
        timestamptz created_at
    }

    TENANT_MEMBERS {
        uuid id PK
        uuid tenant_id FK
        uuid user_id FK
        varchar role "OWNER, TREASURER, AUDITOR, STAFF"
        timestamptz joined_at
    }

    SUBSCRIPTIONS {
        uuid id PK
        uuid tenant_id FK
        varchar plan_code "FREE, PRO, ENTERPRISE"
        varchar status "ACTIVE, PAST_DUE, CANCELED"
        timestamptz current_period_end
    }
```

---

## 2. Domain: Ledger & Accounting ISAK 35 (`ledger_db`)

```mermaid
erDiagram
    FUNDS ||--o{ ACCOUNTS : classifies
    ACCOUNTS ||--o{ ACCOUNTS : parent_of
    ACCOUNTS ||--o{ JOURNAL_LINES : referenced_in
    JOURNAL_ENTRIES ||--|{ JOURNAL_LINES : contains
    JOURNAL_ENTRIES ||--o| JOURNAL_ENTRIES : reverses
    FISCAL_PERIODS }o--|| FUNDS : scopes_period

    FUNDS {
        uuid id PK
        uuid tenant_id
        varchar code "OPR, ZKT, WKF, PMB"
        varchar name "Dana Operasional, Zakat, dll"
        varchar restriction_type "UNRESTRICTED, RESTRICTED"
        boolean is_active
    }

    ACCOUNTS {
        uuid id PK
        uuid tenant_id
        uuid fund_id FK "Nullable untuk Kas Umum"
        uuid parent_id FK
        varchar code "1101, 4101, 5101"
        varchar name
        varchar account_type "ASSET, LIABILITY, NET_ASSET, REVENUE, EXPENSE"
        varchar normal_balance "DEBIT, CREDIT"
        boolean is_system
        boolean is_active
    }

    JOURNAL_ENTRIES {
        uuid id PK
        uuid tenant_id
        varchar entry_number "JRN-2026-0001"
        varchar idempotency_key UK
        date transaction_date
        text description
        varchar source_type "MANUAL, DONATION, REVERSAL"
        uuid source_id "ID donasi jika otomatis"
        varchar status "DRAFT, PENDING_APPROVAL, POSTED, REJECTED"
        varchar receipt_url
        uuid reversed_entry_id FK
        uuid created_by
        uuid approved_by
        timestamptz posted_at
        timestamptz created_at
    }

    JOURNAL_LINES {
        uuid id PK
        uuid tenant_id
        uuid journal_entry_id FK
        uuid account_id FK
        uuid fund_id FK
        bigint debit "Nominal integer Rupiah >= 0"
        bigint credit "Nominal integer Rupiah >= 0"
        text memo
    }

    FISCAL_PERIODS {
        uuid id PK
        uuid tenant_id
        int year
        int month
        varchar status "OPEN, CLOSED"
        uuid closed_by
        timestamptz closed_at
    }

    OUTBOX_EVENTS {
        uuid id PK
        uuid tenant_id
        varchar aggregate_type
        uuid aggregate_id
        varchar event_type
        jsonb payload
        timestamptz published_at
        timestamptz created_at
    }
```

---

## 3. Domain: Donation & Payment (`donation_db`)

```mermaid
erDiagram
    CAMPAIGNS ||--o{ DONATIONS : receives
    DONATIONS ||--o{ PAYMENT_WEBHOOK_LOGS : tracked_by

    CAMPAIGNS {
        uuid id PK
        uuid tenant_id
        uuid fund_id "Logical FK ke ledger_db.funds"
        varchar title
        varchar slug
        bigint target_amount
        bigint collected_amount
        timestamptz start_at
        timestamptz end_at
        varchar status "ACTIVE, COMPLETED, ARCHIVED"
    }

    DONATIONS {
        uuid id PK
        uuid tenant_id
        uuid campaign_id FK
        uuid fund_id
        varchar external_id UK "Idempotency / Invoice ID PG"
        varchar donor_name "Default: Hamba Allah"
        varchar donor_phone
        boolean is_anonymous
        bigint amount
        bigint admin_fee
        varchar payment_method "QRIS, VA_BSI, VA_BRI"
        varchar payment_provider "XENDIT, MIDTRANS"
        varchar status "PENDING, PAID, EXPIRED, FAILED"
        timestamptz paid_at
        timestamptz created_at
    }

    PAYMENT_WEBHOOK_LOGS {
        uuid id PK
        uuid tenant_id
        varchar provider
        varchar event_id UK
        jsonb raw_payload
        boolean processed
        timestamptz received_at
    }
```

---

## 4. Domain: Audit & Notification (`audit_db`)

```mermaid
erDiagram
    AUDIT_LOGS {
        uuid id PK
        uuid tenant_id
        uuid actor_id
        varchar actor_role
        varchar service_name
        varchar action "JOURNAL_POSTED, EXPENSE_APPROVED, ROLE_CHANGED"
        varchar resource_type
        uuid resource_id
        jsonb before_data
        jsonb after_data
        inet ip_address
        timestamptz created_at
    }
```
