# TakmirAmanah (`takmir-fund`) — Backend Microservices (Golang)

**TakmirAmanah** adalah platform SaaS Multi-Tenant untuk akuntabilitas dan transparansi manajemen keuangan masjid & musholla sesuai standar pelaporan entitas nirlaba **ISAK 35** dan pembukuan **Double-Entry Accounting**.

> **Catatan Teknis:** Path Go module internal tetap dipertahankan pada `github.com/masjidfin/backend` dan subject NATS JetStream pada `masjidfin.*` demi kompatibilitas lintas-service tanpa breaking change.

---

## 1. Ringkasan Fitur Utama
- **Multi-Tenant Isolation:** Satu platform melayani ratusan hingga ribuan masjid/musholla dengan isolasi data ketat berbasis PostgreSQL Row-Level Security (RLS).
- **Akuntansi Double-Entry & ISAK 35:** Pemisahan otomatis antara **Dana Tidak Terikat** (Operasional/Infaq Umum) dan **Dana Terikat** (Zakat, Wakaf, Pembangunan, Kurban, Yatim).
- **Donasi Digital & QRIS:** Integrasi Payment Gateway (Midtrans/Xendit) dengan pencatatan jurnal otomatis dan idempotent via Event Bus.
- **Transparansi Publik & TV Display:** API siap pakai untuk layar TV di dalam masjid (laporan mingguan Hari Jumat, laporan harian otomatis selama Ramadan, nama bulan Islami/Hijriah, dan 5 waktu sholat Kemenag RI sesuai koordinat masjid dari TakmirDigital).
- **Immutable Audit Trail:** Rekam jejak lengkap setiap aktivitas bendahara dan pengurus DKM.

---

## 2. Tech Stack
| Komponen | Teknologi |
| :--- | :--- |
| Bahasa Pemrograman | Go (Golang) 1.23+ |
| API Gateway & Edge | Custom Go API Gateway + Traefik / Cloudflared (`saas-network`) |
| Komunikasi Internal | gRPC + Protocol Buffers (`buf`) |
| Message Broker | NATS JetStream |
| Database Utama | PostgreSQL 16 + PgBouncer (`saas-db-network`, Database per Service + RLS) |
| Cache & Rate Limiter | Redis 7 |
| Observability | OpenTelemetry (Jaeger), Prometheus, `log/slog` |
| Database Migration | `golang-migrate` |
| Containerization | Docker & Docker Compose (`masjid-financial`) + Traefik (`saas-network`) |

---

## 3. Daftar Microservices
1. **`api-gateway`** (Port `2000`) — Reverse proxy, subdomain-to-tenant resolver (`*.ltmnukotatangerang.com`), TakmirDigital session guard, rate limiting, Swagger UI (`/swagger`).
2. **`tenant-iam-service`** (HTTP `2001`, gRPC `2006`) — Registrasi masjid, langganan SaaS, manajemen user DKM, Auth (JWT), RBAC.
3. **`ledger-service`** (HTTP `2002`, gRPC `2007`) — *Core Domain*. Chart of Accounts (COA), Jurnal Double-Entry, Saldo Dana, Tutup Buku.
4. **`donation-service`** (HTTP `2003`) — Kampanye donasi, integrasi Payment Gateway/QRIS, webhook receiver.
5. **`reporting-service`** (HTTP `2004`) — Read-model (CQRS) untuk Laporan Arus Kas, Posisi Keuangan (ISAK 35), TV Display, Export PDF/Excel.
6. **`audit-notif-service`** (HTTP `2005`) — Immutable Audit Log & pengiriman notifikasi WhatsApp/Email.

---

## 4. Menjalankan di Lokal (Quick Start)

### Prasyarat
- Go `>= 1.23`, Docker & Docker Compose v2.20+, `make`, `golangci-lint`, `buf`, `migrate` CLI.
- Stack eksternal aktif: `saas-postgres` + `saas-pgbouncer` di `saas-db-network`, `saas-traefik` di `saas-network`, serta `takmir-digital-app` (`takmirdigital.ltmnukotatangerang.com`, port `4000`, atau `http://host.docker.internal:3006` saat local dev).

### Langkah Instalasi
Lihat panduan lengkap Docker & migrasi di **[docs/DEPLOYMENT.md](docs/DEPLOYMENT.md)**. Ringkasan cepat:

```bash
# 1. Salin environment variables & sesuaikan kredensial (termasuk *_WORKER_DB_URL)
cp .env.example .env

# 2. Inisialisasi 5 database & role app_user (RLS) pada saas-postgres (cukup sekali)
make init-db

# 3. Jalankan seluruh stack (infrastruktur Redis/NATS/Jaeger/Prometheus + 11 microservices)
make svc-build
# (Atau tanpa Makefile):
# docker compose --env-file .env -f deployments/docker-compose.services.yml up -d --build

# 4. Cek status seluruh 15 container
make svc-ps
# (Atau tanpa Makefile):
# docker compose --env-file .env -f deployments/docker-compose.services.yml ps

# 5. Cek health & Swagger UI API Gateway (Port standar 2000-2010)
curl http://localhost:2000/healthz
curl http://localhost:2000/readyz
# Buka Swagger UI di browser: http://localhost:2000/swagger (Spec: http://localhost:2000/openapi.yaml)
```

### Perintah Operasional Harian

```bash
# Recreate 1 service tertentu (contoh: api-gateway)
docker compose --env-file .env -f deployments/docker-compose.services.yml up -d --force-recreate api-gateway

# Lihat log service tertentu
make svc-logs SERVICE=api-gateway

# Jalankan infrastruktur saja (saat debug service Go langsung di host)
make infra-up

# Hentikan seluruh stack dengan bersih
make svc-down
```

---

## 5. Catatan Operasional Terbaru
- **Project Name Terpadu:** `docker-compose.services.yml` otomatis memuat `docker-compose.dev.yml` dalam satu project `masjid-financial` tanpa hardcode `container_name` untuk mencegah konflik container.
- **Integrasi TakmirDigital (`takmir-digital-app`):** Secara default Docker/Prod mengarah ke `http://takmir-digital-app:4000` (di `saas-network` / `saas-db-network`). Untuk local dev di host Windows/macOS, set `TAKMIR_AUTH_API_URL=http://host.docker.internal:3006` pada `.env`.
- **Domain & Subdomain Routing (Traefik):**
  - `takmirdigital.ltmnukotatangerang.com` → `takmir-digital-app:4000` (Next.js UI + `/api/auth/*`, dikecualikan dari wildcard API Gateway agar tidak bentrok).
  - `api.ltmnukotatangerang.com` → `api-gateway:2000` (seluruh route API Gateway, `/swagger`, `/openapi.yaml`, `/healthz`).
  - `<slug>.ltmnukotatangerang.com/api/v1/*` → `api-gateway:2000` (resolusi subdomain ke `X-Tenant-ID`). Untuk testing lokal dapat mengirim header `X-Tenant-Slug` atau `Host: <slug>.ltmnukotatangerang.com`.
- **Dokumentasi API (Swagger):** Tersedia langsung di `http://localhost:2000/swagger` (alias `/docs`) dan `http://localhost:2000/openapi.yaml`.
- **Keamanan Port Lokal (`127.0.0.1`):** Seluruh port host di-bind hanya ke `127.0.0.1` (API Gateway `2000`, Prometheus `2008`, Jaeger UI `2009`, NATS Monitor `2010`) agar trafik eksternal hanya masuk melalui Traefik/Cloudflared.
- **Testing Webhook:** Gunakan endpoint simulator lokal di `POST /api/v1/webhooks/payments/mock` saat mode `APP_ENV=development`.
