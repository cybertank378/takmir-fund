# Architecture Decision Records & Project Memory (DECISIONS.md)

Catatan keputusan arsitektur kunci (*ADR*) beserta alasan dan *trade-off*-nya agar konteks tidak hilang antar sesi pengerjaan.

---

## ADR-001: Multi-Tenancy Menggunakan Shared Database per Service + PostgreSQL RLS
- **Tanggal:** 2026-12-16
- **Status:** Accepted
- **Keputusan:** Setiap microservice memiliki 1 database PostgreSQL yang dibagi oleh semua tenant (*Shared Schema*), dengan isolasi ditegakkan oleh PostgreSQL Row-Level Security (`FORCE ROW LEVEL SECURITY`) menggunakan variabel sesi transaksi `app.current_tenant`.
- **Alasan:** Biaya infrastruktur jauh lebih hemat dibandingkan *Database-per-Tenant* saat melayani ribuan masjid/musholla (termasuk paket gratis), migrasi skema jauh lebih mudah dikelola, sementara RLS mencegah kebocoran data akibat kelalaian developer di level kode.
- **Konsekuensi:** Aplikasi wajib menggunakan role DB non-superuser (`app_user`) dan seluruh query wajib berada dalam transaksi yang memanggil `SET LOCAL`.

## ADR-002: Representasi Uang Menggunakan `BIGINT` (int64)
- **Tanggal:** 2026-12-16
- **Status:** Accepted
- **Keputusan:** Seluruh nominal Rupiah disimpan dalam `BIGINT` di PostgreSQL dan `int64` di Golang (tanpa desimal sen, 1 unit = Rp 1).
- **Alasan:** Transaksi kas dan donasi masjid di Indonesia menggunakan Rupiah bulat. `int64` menghilangkan risiko *floating-point rounding error*, lebih cepat diagregasi di SQL, dan mendukung nominal hingga ~9 kuadriliun Rupiah.

## ADR-003: Append-Only Ledger (Immutability dengan Jurnal Pembalik)
- **Tanggal:** 2026-12-16
- **Status:** Accepted
- **Keputusan:** Jurnal yang sudah berstatus `POSTED` tidak boleh di-`UPDATE` atau di-`DELETE`, ditegakkan di layer aplikasi dan trigger database.
- **Alasan:** Kepercayaan jamaah terhadap pengurus DKM bergantung pada integritas laporan keuangan. Kesalahan input harus transparan melalui mekanisme *Reversal Entry*.

## ADR-004: NATS JetStream + Transactional Outbox untuk Event Bus
- **Tanggal:** 2026-12-16
- **Status:** Accepted
- **Keputusan:** Menggunakan NATS JetStream dibandingkan Apache Kafka untuk komunikasi asinkron antar-service.
- **Alasan:** NATS JetStream memiliki jejak memori sangat ringan, mudah dijalankan di lokal maupun cluster kecil, mendukung *at-least-once delivery* dan *stream persistence*, serta sangat idiomatik dengan ekosistem Golang.

## ADR-005: `pgx/v5` Tanpa ORM (No GORM)
- **Tanggal:** 2026-12-16
- **Status:** Accepted
- **Keputusan:** Menggunakan `pgx/v5` secara langsung (opsional dibantu `sqlc`) untuk akses database.
- **Alasan:** Memastikan kontrol eksplisit atas transaksi database, pemanggilan `set_config` untuk RLS, dan query agregasi laporan keuangan ISAK 35 yang kompleks.

## ADR-006: Delegasi Autentikasi & Identitas User/Masjid ke TakmirDigital Auth API (`db_takmir`)
- **Tanggal:** 2026-12-16
- **Status:** Accepted
- **Keputusan:**
  - Seluruh autentikasi pengguna (`login`, `logout`, `me`, `register`, `verify-email`, `forgot/reset/change-password`) menggunakan **TakmirDigital Auth API** (`/api/auth/*` dengan `HttpOnly` JWT cookie `takmir_session`, referensi: `docs/dokumentasi_api_takmir_digital.md`).
  - Database sumber kebenaran identitas user & masjid (`users`, `mosques`, `takmirs`) adalah `db_takmir` pada `saas-postgres` (`postgresql://saas_admin:<PASSWORD>@saas-pgbouncer:5432/db_takmir`).
  - Middleware autentikasi di backend Golang memvalidasi sesi melalui endpoint `GET /api/auth/me` (dengan forwarding cookie `takmir_session`), lalu memetakan `actor.mosqueId` sebagai `tenant_id`, `actor.id` sebagai `user_id`, dan `actor.role` (`PENGURUS_MASJID`, `ADMIN_LTMNU`, `SUPER_ADMIN`) ke `pkg/tenantctx` untuk isolasi RLS (`app.current_tenant`) di database layanan keuangan (`ledger_db`, `donation_db`, `reporting_db`, `audit_db`).
- **Alasan:** Mencegah duplikasi akun, password, dan data profil masjid dengan sistem TakmirDigital LTMNU yang sudah berjalan di produksi.
- **Konsekuensi:** Layanan keuangan tidak menyimpan tabel `users`/password sendiri. `tenant-iam-service` (jika digunakan) hanya menyimpan konfigurasi keuangan spesifik per-masjid (misalnya `approval_threshold` atau preferensi integrasi payment gateway) yang direferensikan ke `mosqueId` dari `db_takmir`.
