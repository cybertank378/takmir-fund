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

Disarankan menggunakan `golang-migrate` via `Makefile` (`make migrate-all-up` atau `make migrate-up SERVICE=<nama-service>`), atau jalankan berurutan via `psql`:

```powershell
# 1. tenant_iam_db (0001 s/d 0007)
Get-Content services/tenant-iam-service/migrations/0001_init.up.sql -Raw | docker exec -i saas-postgres psql -v ON_ERROR_STOP=1 -U saas_admin -d tenant_iam_db
Get-Content services/tenant-iam-service/migrations/0002_slug_lookup.up.sql -Raw | docker exec -i saas-postgres psql -v ON_ERROR_STOP=1 -U saas_admin -d tenant_iam_db
Get-Content services/tenant-iam-service/migrations/0003_mosque_metadata.up.sql -Raw | docker exec -i saas-postgres psql -v ON_ERROR_STOP=1 -U saas_admin -d tenant_iam_db
Get-Content services/tenant-iam-service/migrations/0004_public_identity_lookup.up.sql -Raw | docker exec -i saas-postgres psql -v ON_ERROR_STOP=1 -U saas_admin -d tenant_iam_db
Get-Content services/tenant-iam-service/migrations/0005_adoption_and_upgrade.up.sql -Raw | docker exec -i saas-postgres psql -v ON_ERROR_STOP=1 -U saas_admin -d tenant_iam_db
Get-Content services/tenant-iam-service/migrations/0006_admin_billing_management.up.sql -Raw | docker exec -i saas-postgres psql -v ON_ERROR_STOP=1 -U saas_admin -d tenant_iam_db
Get-Content services/tenant-iam-service/migrations/0007_custom_domain_verification.up.sql -Raw | docker exec -i saas-postgres psql -v ON_ERROR_STOP=1 -U saas_admin -d tenant_iam_db

# 2. ledger_db (0001 s/d 0002)
Get-Content services/ledger-service/migrations/0001_init.up.sql -Raw | docker exec -i saas-postgres psql -v ON_ERROR_STOP=1 -U saas_admin -d ledger_db
Get-Content services/ledger-service/migrations/0002_phase7a_parity.up.sql -Raw | docker exec -i saas-postgres psql -v ON_ERROR_STOP=1 -U saas_admin -d ledger_db

# 3. donation_db (0001 s/d 0003)
Get-Content services/donation-service/migrations/0001_init.up.sql -Raw | docker exec -i saas-postgres psql -v ON_ERROR_STOP=1 -U saas_admin -d donation_db
Get-Content services/donation-service/migrations/0002_donation_state_machine.up.sql -Raw | docker exec -i saas-postgres psql -v ON_ERROR_STOP=1 -U saas_admin -d donation_db
Get-Content services/donation-service/migrations/0003_pledges.up.sql -Raw | docker exec -i saas-postgres psql -v ON_ERROR_STOP=1 -U saas_admin -d donation_db

# 4. reporting_db (0001 s/d 0002)
Get-Content services/reporting-service/migrations/0001_init.up.sql -Raw | docker exec -i saas-postgres psql -v ON_ERROR_STOP=1 -U saas_admin -d reporting_db
Get-Content services/reporting-service/migrations/0002_report_jobs.up.sql -Raw | docker exec -i saas-postgres psql -v ON_ERROR_STOP=1 -U saas_admin -d reporting_db

# 5. audit_db (0001)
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

---

## 7. Arsitektur DNS CNAME, On-Demand TLS, & Resolusi Custom Domain (`X-Tenant-Domain`)

Fitur **Custom Domain Masjid** (terkunci khusus paket **`PRO`** dan **`ENTERPRISE`**) memungkinkan masjid menggunakan domain sendiri (misal `keuangan.masjidalikhlas.or.id`) dengan sertifikat HTTPS otomatis dari Let's Encrypt serta isolasi penuh multi-tenant PostgreSQL RLS.

### A. Konfigurasi DNS & Environment Variables (`ltmnukotatangerang.com`)

Dilakukan **satu kali** oleh Admin Platform pada panel DNS Cloudflare / registrar domain `ltmnukotatangerang.com`:

| Tipe | Name / Host | Target / Value | Proxy Status | TTL |
| :--- | :--- | :--- | :--- | :--- |
| **`A`** | `cname` (`cname.ltmnukotatangerang.com`) | `<IP_PUBLIK_VPS_PRODUKSI>` | **DNS Only (Grey Cloud)** | Auto / 300 |

> **Penting:** Status proxy **WAJIB `DNS Only` (Grey Cloud)** apabila menggunakan Cloudflare agar trafik HTTPS custom domain masjid langsung masuk ke Reverse Proxy VPS untuk negosiasi sertifikat **On-Demand TLS** (tidak terhalang SSL Cloudflare universal yang tidak mencakup domain eksternal masjid).

Pastikan environment variable berikut selaras di `.env`:
```env
BASE_DOMAIN=ltmnukotatangerang.com
GATEWAY_BASE_DOMAIN=ltmnukotatangerang.com
CNAME_TARGET_DOMAIN=cname.ltmnukotatangerang.com
```

---

### B. Konfigurasi Reverse Proxy On-Demand TLS (Caddy)

Gunakan **Caddy v2** pada network Docker `saas-network` (sama dengan `api-gateway`) dengan fitur **On-Demand TLS** dan endpoint penjaga **`ask`** menuju `http://api-gateway:2000/api/v1/public/domains/check`.

Endpoint `ask` akan membalas `200 OK` **hanya** apabila custom domain tersebut berstatus **`VERIFIED`** dan tenant berstatus **`ACTIVE`** di `tenant_iam_db` (selain itu membalas `404 DOMAIN_NOT_VERIFIED`). Mekanisme ini mencegah pihak luar menyalahgunakan kuota sertifikat Let's Encrypt VPS dengan mengarahkan domain sembarangan ke IP server.

#### 1. Contoh `Caddyfile` Siap Salin (`deployments/caddy/Caddyfile`)
```caddyfile
{
    email admin@ltmnukotatangerang.com

    on_demand_tls {
        # Endpoint penjaga: Caddy hanya menerbitkan SSL Let's Encrypt jika HTTP 200
        ask http://api-gateway:2000/api/v1/public/domains/check
    }
}

# Catch-all HTTPS untuk seluruh Custom Domain Masjid yang telah VERIFIED
https:// {
    tls {
        on_demand
    }

    # Proxy API langsung ke api-gateway dengan header X-Tenant-Domain
    handle /api/* {
        reverse_proxy api-gateway:2000 {
            header_up X-Tenant-Domain {http.request.host}
            header_up X-Forwarded-Host {http.request.host}
            header_up X-Forwarded-Proto {http.request.scheme}
        }
    }

    # Proxy halaman publik / portal transparansi ke frontend Next.js (`takmir-financial` di port 2011)
    handle {
        reverse_proxy takmir-financial:2011 {
            header_up X-Tenant-Domain {http.request.host}
            header_up X-Forwarded-Host {http.request.host}
            header_up X-Forwarded-Proto {http.request.scheme}
        }
    }
}
```

#### 2. Contoh Service Caddy di Docker Compose
```yaml
services:
  caddy-custom-domains:
    image: caddy:2.9-alpine
    restart: unless-stopped
    ports:
      - "80:80"
      - "443:443"
    volumes:
      - ./deployments/caddy/Caddyfile:/etc/caddy/Caddyfile:ro
      - caddy_data:/data
      - caddy_config:/config
    networks:
      - saas-network

volumes:
  caddy_data:
  caddy_config:

networks:
  saas-network:
    external: true
```

#### 3. Verifikasi Endpoint Penjaga (`ask`) dari VPS
```bash
# Domain yang sudah VERIFIED & ACTIVE -> HTTP 200 {"success":true,"data":{"verified":true,"tenant":{...}}}
curl -i "http://127.0.0.1:2000/api/v1/public/domains/check?domain=keuangan.masjidalikhlas.or.id"

# Domain asing / belum verifikasi -> HTTP 404 DOMAIN_NOT_VERIFIED (Caddy menolak terbitkan SSL)
curl -i "http://127.0.0.1:2000/api/v1/public/domains/check?domain=domain-asing.example.net"
```

---

### C. Alur Resolusi `X-Tenant-Domain` End-to-End & Isolasi PostgreSQL RLS

Setiap request yang datang melalui custom domain masjid mengalir sebagai berikut:

```text
Browser (https://keuangan.masjidalikhlas.or.id)
  └─► Reverse Proxy (Caddy On-Demand TLS, ask -> GET /api/v1/public/domains/check)
        └─► takmir-financial (Next.js BFF, port 2011)
              │  Meneruskan header: X-Tenant-Domain: keuangan.masjidalikhlas.or.id
              ▼
            api-gateway (port 2000 — SubdomainTenantMiddleware / TenantHostResolver)
              │  1. Cek X-Tenant-Slug / subdomain *.<BASE_DOMAIN>
              │  2. Jika kosong, baca X-Tenant-Domain (atau Host eksternal)
              │  3. Lookup cache in-memory TTL 5 menit; jika miss, panggil gRPC:
              ▼
            tenant-iam-service (gRPC port 2006 — TenantService.GetTenantByDomain)
              │  Query SECURITY DEFINER: resolve_tenant_by_custom_domain(p_domain)
              │  (HANYA mengembalikan baris dengan custom_domain_status = 'VERIFIED')
              ▼
            api-gateway menyuntikkan header ke downstream:
              • Jika tidak ditemukan / belum VERIFIED -> HTTP 404 DOMAIN_NOT_FOUND
              • Jika tenant SUSPENDED                -> HTTP 403 TENANT_SUSPENDED
              • Jika ACTIVE                          -> inject X-Tenant-ID & X-Tenant-Slug
              ▼
            Downstream Microservices (ledger / donation / reporting / audit-notif)
              └─► TxManager mengeksekusi `SET LOCAL app.current_tenant = '<tenant_uuid>'`
                  sehingga PostgreSQL Row-Level Security (RLS) mengisolasi data masjid secara ketat.
```

---

### D. Panduan 3 Langkah bagi Ketua DKM Masjid (`OWNER`)

Pastikan paket langganan masjid sudah berstatus **`PRO`** atau **`ENTERPRISE`** aktif:

1. **Input Custom Domain di Dashboard:**
   - Masuk sebagai **Ketua DKM (`OWNER`)**, buka menu **Pengaturan -> Tab `Domain & Paket SaaS`**.
   - Masukkan domain FQDN masjid (contoh: `keuangan.masjidalikhlas.or.id` — bukan `localhost`, bukan alamat IP, dan bukan subdomain `*.ltmnukotatangerang.com`), lalu klik **Simpan Custom Domain**.
   - Sistem akan menetapkan status **`PENDING_DNS`** dan menampilkan nilai **Token Verifikasi TXT** (`takmiramanah-verify=<random_hex_20>`).
2. **Pasang Record DNS (`CNAME` & `TXT`) di Registrar / Cloudflare Masjid:**
   - Tambahkan dua record berikut pada DNS domain masjid:
     | Tipe | Host / Name | Target / Value | Proxy (jika Cloudflare) |
     | :--- | :--- | :--- | :--- |
     | **`CNAME`** | `keuangan` (atau subdomain pilihan) | `cname.ltmnukotatangerang.com` | **DNS Only (Grey Cloud)** |
     | **`TXT`** | `_takmiramanah-verify.keuangan` | `takmiramanah-verify=<token_dari_dashboard>` | — |
   - Tunggu propagasi DNS (umumnya 1–10 menit).
3. **Klik `Verifikasi DNS Sekarang`:**
   - Kembali ke tab **`Domain & Paket SaaS`** dan klik **`Verifikasi DNS Sekarang`** (`POST /api/v1/tenants/me/custom-domain/verify`).
   - Jika kedua record `CNAME` dan `TXT` cocok, status berubah menjadi **`VERIFIED`**, cache domain di API Gateway diperbarui, dan saat pengunjung pertama mengakses `https://keuangan.masjidalikhlas.or.id`, Reverse Proxy otomatis menerbitkan sertifikat SSL Let's Encrypt dalam beberapa detik.
   - Jika salah satu record belum terpropagasi, sistem menampilkan pesan diagnostik spesifik (record `CNAME` atau `TXT` mana yang belum sesuai) agar pengurus dapat langsung memperbaikinya.
