# AGENTS.md (Panduan Utama AI Coding Agent)

Dokumen ini adalah sumber kebenaran operasional bagi setiap AI Agent (Claude, Gemini, Cursor, Copilot, dll.) yang bekerja pada repositori **TakmirAmanah (`takmir-fund`) — Backend Golang Microservices SaaS Akuntabilitas & Transparansi Keuangan Masjid & Musholla**.

---

## 1. Konteks Proyek
- **Produk & Domain:** **TakmirAmanah (`takmir-fund`)** — SaaS Multi-Tenant Manajemen Keuangan Masjid/Musholla berbasis standar pelaporan entitas nirlaba **ISAK 35** (Pemisahan Dana Terikat & Tidak Terikat) dan pembukuan **Double-Entry Accounting**.
- **Kompatibilitas Internal:** Path Go module `github.com/masjidfin/backend` dan subject/stream NATS JetStream (`masjidfin.*`) tetap dipertahankan agar tidak memicu breaking change.
- **Backend Stack:** Go 1.23+, PostgreSQL 16 (Row-Level Security), NATS JetStream (Event Bus), gRPC + Protobuf (Internal RPC), REST/HTTP (via Chi/Echo di API Gateway & BFF), Redis (Cache/Rate Limit/Idempotency).
- **Frontend Stack (Repo Terpisah):** Next.js App Router (TypeScript) dengan Hexagonal Architecture + DDD.

---

## 2. Perintah Build, Test, & Operasional
Jalankan perintah berikut dari root monorepo (atau direktori masing-masing service):

```bash
# Menjalankan infrastruktur lokal (Postgres, Redis, NATS, Mailpit)
docker compose -f deployments/docker-compose.dev.yml up -d

# Menjalankan migrasi database untuk service tertentu
make migrate-up SERVICE=ledger-service

# Generate Protobuf (gRPC)
make proto-gen

# Menjalankan semua unit test dengan race detector
go test -race -v ./...

# Menjalankan integration test (membutuhkan Docker/Testcontainers)
go test -tags=integration -race -v ./services/ledger-service/...

# Linting & static analysis (wajib lulus sebelum commit)
golangci-lint run ./...

# Build binary semua service
make build-all
```

---

## 3. Aturan Mutlak (HARD CONSTRAINTS — DILARANG DILANGGAR)
1. **DILARANG menggunakan `float32` atau `float64` untuk nilai uang/nominal.**
   - Gunakan `int64` (satuan terkecil Rupiah, misal `10000` = Rp 10.000) atau `shopspring/decimal` untuk perhitungan persentase/bagi hasil.
2. **DILARANG melakukan `UPDATE` atau `DELETE` pada tabel `journal_entries` dan `journal_lines` yang sudah berstatus `POSTED`.**
   - Koreksi transaksi WAJIB menggunakan **Jurnal Pembalik (*Reversal Entry*)** dan membuat jurnal baru.
3. **DILARANG melakukan query database tanpa konteks `tenant_id`.**
   - Setiap transaksi database WAJIB mengeksekusi `SET LOCAL app.current_tenant = '<tenant_uuid>'` melalui middleware/TxManager agar PostgreSQL Row-Level Security (RLS) bekerja.
4. **DILARANG memanggil database milik service lain secara langsung.**
   - Komunikasi lintas-service hanya melalui **gRPC** (sinkron) atau **NATS JetStream** (asinkron).
5. **WAJIB memastikan keseimbangan Double-Entry (`SUM(debit) == SUM(credit)`)** sebelum melakukan commit transaksi jurnal di level Domain maupun Database.
6. **WAJIB menerapkan Idempotency Key** pada setiap endpoint pembuatan transaksi keuangan dan handler webhook Payment Gateway.

---

## 4. Konvensi Kode Golang
- **Struktur Service:** Ikuti Clean/Hexagonal Architecture di dalam setiap service (`cmd/`, `internal/domain/`, `internal/application/`, `internal/adapter/`, `internal/infrastructure/`).
- **Error Handling:** Gunakan sentinel errors di layer domain (`ErrUnbalancedJournal`, `ErrInsufficientFund`, `ErrTenantMismatch`). Bungkus error dengan `fmt.Errorf("context: %w", err)`.
- **Logging:** Gunakan standard library `log/slog` (JSON format). Selalu sertakan `tenant_id`, `request_id`, dan `trace_id` dari `context.Context`.
- **Context Propagation:** Parameter pertama setiap fungsi I/O (DB, gRPC, HTTP, NATS) WAJIB `ctx context.Context`.

---

## 5. Peta Dokumen Referensi
Sebelum membuat fitur baru, baca dokumen relevan berikut:
- `docs/PRD.md` — Tujuan bisnis, persona, fitur, alur utama.
- `docs/REQUIREMENT.md` — Spesifikasi FR & NFR.
- `docs/ARCHITECTURE.md` — Topologi microservices, event flow, struktur folder.
- `docs/ERD.md` & `docs/DATABASE.md` — Relasi tabel, DDL, dan policy RLS.
- `docs/API.md` — Kontrak REST API & gRPC.
- `docs/SECURITY.md` — Aturan keamanan, auth, dan isolasi tenant.
- `docs/RULES.md` — Aturan library yang boleh/dilarang & standar testing.
- `docs/PHASES.md` & `docs/DECISIONS.md` — Status progres dan catatan ADR.
