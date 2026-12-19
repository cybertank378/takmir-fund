# Panduan Menjalankan Docker & Microservices (`DEPLOYMENT.md`)

Panduan operasional lengkap untuk menjalankan seluruh infrastruktur dan **6 microservices Go + 5 background worker** MasjidFin / TakmirFund menggunakan Docker Compose.

---

## 1. Prasyarat Infrastruktur Eksternal

Pastikan container bersama berikut sudah berjalan pada network Docker `saas-db-network`:
- **`saas-postgres`** (PostgreSQL 16) & **`saas-pgbouncer`** (port host `127.0.0.1:6432`)
- **`takmir-waha-gateway`** (WAHA Self-Hosted WhatsApp Gateway di port `4008`)
- **TakmirDigital Auth API** (`/api/auth/*`, local dev `http://localhost:3006` atau Docker `http://localhost:4000`)

Cek status container & network:
```powershell
docker ps --format "table {{.Names}}\t{{.Status}}\t{{.Ports}}"
docker network inspect saas-db-network --format "{{.Name}}"
```

---

## 2. Siapkan Environment Variables (`.env`)

Salin `.env.example` menjadi `.env` (jika belum ada) dan lengkapi kredensial:
```powershell
Copy-Item .env.example .env
```

Pastikan variabel penting berikut sudah terisi di `.env`:
- `POSTGRES_APP_USER` & `POSTGRES_APP_PASSWORD` (`app_user` non-superuser untuk penegakan RLS)
- `TENANT_IAM_WORKER_DB_URL`, `LEDGER_WORKER_DB_URL`, `DONATION_WORKER_DB_URL` (menggunakan host `saas-pgbouncer:5432`)
- `TAKMIR_AUTH_API_URL` (gunakan `http://host.docker.internal:3006` jika TakmirDigital jalan di host Windows/macOS, atau nama container bila di network Docker yang sama)
- `WA_SELF_HOSTED_BASE_URL` (`http://takmir-waha-gateway:4008`), `WA_SELF_HOSTED_API_KEY`, `WA_SELF_HOSTED_SESSION`

---

## 3. Inisialisasi Database & Migrasi SQL (Pertama Kali)

### A. Buat Role `app_user`, 5 Database, & Fungsi `pgbouncer.user_lookup`
```powershell
Get-Content deployments/postgres/init-databases.sql -Raw | docker exec -i saas-postgres psql -v ON_ERROR_STOP=1 -U saas_admin -d postgres
```

### B. Jalankan Migrasi SQL untuk Kelima Service
```powershell
# 1. tenant_iam_db
Get-Content services/tenant-iam-service/migrations/0001_init.up.sql -Raw | docker exec -i saas-postgres psql -v ON_ERROR_STOP=1 -U saas_admin -d tenant_iam_db
Get-Content services/tenant-iam-service/migrations/0002_slug_lookup.up.sql -Raw | docker exec -i saas-postgres psql -v ON_ERROR_STOP=1 -U saas_admin -d tenant_iam_db

# 2. ledger_db
Get-Content services/ledger-service/migrations/0001_init.up.sql -Raw | docker exec -i saas-postgres psql -v ON_ERROR_STOP=1 -U saas_admin -d ledger_db

# 3. donation_db
Get-Content services/donation-service/migrations/0001_init.up.sql -Raw | docker exec -i saas-postgres psql -v ON_ERROR_STOP=1 -U saas_admin -d donation_db

# 4. reporting_db
Get-Content services/reporting-service/migrations/0001_init.up.sql -Raw | docker exec -i saas-postgres psql -v ON_ERROR_STOP=1 -U saas_admin -d reporting_db

# 5. audit_db
Get-Content services/audit-notif-service/migrations/0001_init.up.sql -Raw | docker exec -i saas-postgres psql -v ON_ERROR_STOP=1 -U saas_admin -d audit_db
```

---

## 4. Menjalankan Infrastruktur Lokal (Redis 7 & NATS JetStream)

```powershell
docker compose -f deployments/docker-compose.dev.yml up -d --wait
```

Verifikasi container sehat:
- `masjidfin-redis` → port `6379`
- `masjidfin-nats` → port `4222` (client) & `2010` (monitoring: `http://localhost:2010/healthz`)
- `masjidfin-prometheus` → port `2008` (`http://localhost:2008`)
- `masjidfin-jaeger` → port `2009` (`http://localhost:2009`) & OTLP gRPC `4317`

---

## 5. Build & Menjalankan Seluruh Microservices Go

Jalankan seluruh 6 API + 5 worker (`api-gateway`, `tenant-iam`, `ledger`, `donation`, `reporting`, `audit-notif`):

```powershell
docker compose --env-file .env -f deployments/docker-compose.services.yml up -d --build
```

### Daftar Container & Port (Standar Rentang `2000–2010`)
| Container | Tipe | Port Internal | Port Host |
| :--- | :--- | :--- | :--- |
| `masjidfin-api-gateway` | API Gateway | `2000` | `2000` (`GATEWAY_PORT`) |
| `masjidfin-tenant-iam-api` | HTTP + gRPC | `2001` / `2006` | Internal `saas-db-network` |
| `masjidfin-tenant-iam-worker` | Outbox Relay | — | Internal |
| `masjidfin-ledger-api` | HTTP + gRPC | `2002` / `2007` | Internal `saas-db-network` |
| `masjidfin-ledger-worker` | NATS Consumer + Outbox | — | Internal |
| `masjidfin-donation-api` | HTTP + Webhook | `2003` | Internal `saas-db-network` |
| `masjidfin-donation-worker` | Outbox Relay | — | Internal |
| `masjidfin-reporting-api` | HTTP + Export PDF/Excel | `2004` | Internal `saas-db-network` |
| `masjidfin-reporting-worker` | CQRS Projector | — | Internal |
| `masjidfin-audit-notif-api` | HTTP | `2005` | Internal `saas-db-network` |
| `masjidfin-audit-notif-worker` | Audit + WAHA Notifier | — | Internal |
| `masjidfin-prometheus` | Prometheus UI | `9090` | `2008` (`PROMETHEUS_PORT`) |
| `masjidfin-jaeger` | Jaeger UI / OTLP | `16686` / `4317` | `2009` (`JAEGER_UI_PORT`) |
| `masjidfin-nats` | NATS Monitor | `8222` | `2010` (`NATS_MONITOR_PORT`) |

---

## 6. Verifikasi, Logs, & Operasional Harian

### Cek Health API Gateway
```powershell
Invoke-RestMethod http://localhost:2000/healthz
Invoke-RestMethod http://localhost:2000/readyz
```

### Lihat Status & Log Container
```powershell
# Status semua container microservices
docker compose --env-file .env -f deployments/docker-compose.services.yml ps

# Follow log seluruh service
docker compose --env-file .env -f deployments/docker-compose.services.yml logs -f

# Follow log service tertentu (misal ledger-api & ledger-worker)
docker compose --env-file .env -f deployments/docker-compose.services.yml logs -f ledger-api ledger-worker
```

### Rebuild Satu Service Setelah Perubahan Kode
```powershell
docker compose --env-file .env -f deployments/docker-compose.services.yml up -d --build ledger-api ledger-worker
```

### Menghentikan Stack
```powershell
# Hentikan microservices Go
docker compose --env-file .env -f deployments/docker-compose.services.yml down

# Hentikan Redis & NATS (data volume tetap tersimpan)
docker compose -f deployments/docker-compose.dev.yml down

# Reset total Redis & NATS (hapus volume)
docker compose -f deployments/docker-compose.dev.yml down -v
```
