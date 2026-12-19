# Execution Checklist per Phase (PHASES.md)

Gunakan file ini untuk melacak progres konkret di setiap sesi pengerjaan. Tandai `[x]` setelah lulus `go test -race ./...` dan `golangci-lint run`.

---

## Fase 0: Foundation & Shared Packages
- [x] Inisialisasi `go.work` dan struktur direktori `pkg/`, `services/`, `api/proto/`, `deployments/`.
- [x] Setup `deployments/docker-compose.dev.yml` (PostgreSQL 16 dengan init script 5 DB & role `app_user`, Redis 7, NATS JetStream).
- [x] Implementasi `pkg/tenantctx` (inject & extract `tenant_id`, `user_id`, `role`).
- [x] Implementasi `pkg/database` (`pgxpool` + `WithTenantTx` yang mengeksekusi `set_config('app.current_tenant', ...)`).
- [x] Implementasi `pkg/logger` (`log/slog` JSON + request_id).
- [x] Implementasi `pkg/messaging` (NATS JetStream publisher/subscriber & Outbox poller).
- [x] Buat `Makefile` untuk `migrate`, `proto-gen`, `test`, `lint`.

## Fase 1: `tenant-iam-service` (Terintegrasi TakmirDigital Auth & `db_takmir` — ADR-006)
- [x] Migrasi SQL `tenant_iam_db` (`tenant_configs`, `tenant_finance_roles`, `subscriptions`, `outbox_events`) + Policy RLS (`FORCE ROW LEVEL SECURITY`).
- [x] Implementasi TakmirDigital Auth Adapter & Middleware (`GET /api/auth/me` via cookie `takmir_session` + cache Redis + injeksi `pkg/tenantctx`).
- [x] Endpoint `POST /tenants/activate` (onboarding keuangan masjid + publish `masjidfin.tenant.created` via Outbox), `GET/PATCH /tenants/me`, dan `GET/POST /tenants/members` (role finansial `OWNER`/`TREASURER`/`AUDITOR`).
- [x] Implementasi gRPC server `TenantService` (`GetTenantConfig`, `VerifyMembership`) + Protobuf di `api/proto/`.
- [x] Integration test isolasi RLS antar-tenant di `tenant_iam_db` (`app_user` via PgBouncer).

## Fase 2: `ledger-service` (Core Domain)
- [x] Migrasi SQL `ledger_db` (`funds`, `accounts`, `journal_entries`, `journal_lines`, `fiscal_periods`, `outbox_events`) + Policy RLS (`FORCE ROW LEVEL SECURITY`) + Trigger immutability (`journal_entries` & `journal_lines`) + Constraint trigger Double-Entry + partial unique index anti double-reversal.
- [x] NATS consumer `masjidfin.tenant.created` -> Auto-seed Dana (`OPR`, `ZKT`, `WKF`, `PMB`, `YTM`) & COA standar ISAK 35 secara idempotent (`ON CONFLICT DO NOTHING`) + Outbox relay worker (`masjidfin.ledger.journal_posted`).
- [x] Domain entity & validator Double-Entry (`int64` Rupiah, `SUM(debit) == SUM(credit)`, cek periode tutup buku, cek saldo dana terikat dengan `FOR UPDATE` lock, validasi transfer aset dalam dana sama).
- [x] Integrasi `pkg/middleware.TakmirAuth` + gRPC client ke `tenant-iam-service` (`GetTenantConfig` dengan cache TTL 5 menit & `VerifyMembership` untuk RBAC `OWNER`/`TREASURER`).
- [x] Use case & REST API (`Idempotency-Key` wajib): `GET /funds`, `GET /accounts`, `GET /journals`, `RecordIncome`, `RecordExpense` (cek `approval_threshold`), `RecordTransfer`, `ApproveJournal`, `ReverseJournal`, `CloseFiscalPeriod` + gRPC server `LedgerService` (`GetFundSummary`).
- [x] Unit test domain >= 80% & integration test RLS + Immutability trigger (`journal_entries` & `journal_lines`) + Double-Entry DB constraint di `ledger_db` (`app_user` via PgBouncer).

## Fase 3: `donation-service`
- [x] Tambah RPC `GetTenantBySlug` di `tenant-iam-service` + Migrasi SQL `donation_db` (`campaigns`, `donations`, `payment_webhook_logs`, `outbox_events`) + Policy RLS (`FORCE ROW LEVEL SECURITY`).
- [x] Adapter Payment Gateway (interface `PaymentProvider` + implementasi Xendit, Midtrans, & Mock Provider khusus `APP_ENV=development` dengan `crypto/subtle.ConstantTimeCompare`).
- [x] Use case & REST API: kelola kampanye (`POST/GET /donations/campaigns` dengan `TakmirAuth` + RBAC) & donasi publik (`GET /public/{slug}/campaigns`, `POST /public/{slug}/donations` dengan `Idempotency-Key` & `external_id` ber-prefix `tenant_id`).
- [x] Endpoint Webhook (`POST /webhooks/payments/{provider}`) dengan verifikasi signature constant-time, anti-replay (`payment_webhook_logs`), update `collected_amount` atomik, dan tulis `masjidfin.donation.paid` via Outbox + worker relay.
- [x] Consumer `masjidfin.donation.paid` di `ledger-service` (`idempotency_key = "donation:" + donation_id`, auto-mapping COA ISAK 35) + integration test RLS, replay attack, dan alur E2E ke `ledger_db`.

## Fase 4: `reporting-service` & `audit-notif-service`
- [x] Enrich payload `masjidfin.ledger.journal_posted` di `ledger-service` + Migrasi SQL `reporting_db` (`processed_journal_events`, `fund_balances`, `account_balances`, `journal_read_ledger`) + Policy RLS.
- [x] `reporting-service`: Consumer idempotent `masjidfin.ledger.journal_posted` (update read-model + invalidasi cache Redis) + REST API Laporan Jumat, Neraca ISAK 35, Laporan Aktivitas, dan Public TV Display (cache Redis + cek `public_transparency_enabled`).
- [x] `reporting-service`: Generator Export Excel (`.xlsx`) & PDF berkop masjid berbasis `int64` Rupiah.
- [x] `audit-notif-service`: Migrasi SQL `audit_db` (`audit_logs` + trigger immutability `BEFORE UPDATE OR DELETE`, `notification_logs` anti-duplikat) + Policy RLS + Consumer `masjidfin.>` + adapter WAHA Self-Hosted (`takmir-waha-gateway:4008`) dengan masking PII.
- [x] Unit & integration test: isolasi RLS `reporting_db` & `audit_db`, idempotency consumer, trigger immutability `audit_logs`, Redis cache, Export PDF/Excel, dan adapter WAHA.

## Fase 5: API Gateway & Production Readiness
- [x] Konfigurasi API Gateway (Routing, Subdomain-to-Tenant-ID resolver, Rate Limiting, CORS).
- [x] Integrasi OpenTelemetry tracing lintas-service.
- [x] Load test & cross-tenant security audit.
