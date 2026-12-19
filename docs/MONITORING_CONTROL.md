# Service Monitoring & Docker Container Control Specification (MONITORING_CONTROL.md)

Dokumen ini mengatur arsitektur pemantauan kesehatan microservices real-time dan mekanisme kontrol siklus container Docker fisik (**Start / Stop / Restart**) secara langsung dari halaman `/dashboard/monitoring` di aplikasi **TakmirAmanah**.

---

## 1. Aturan Otorisasi & Pemisahan Peran (RBAC)

Sesuai prinsip pemisahan peran SaaS (`ADR-FE-007`), kontrol container produksi/staging hanya dapat diakses oleh pengelola infrastruktur tertinggi:

| Role | Akses `/dashboard/monitoring` | Akses `GET /api/monitoring/health` | Akses `POST /api/monitoring/services/{id}/{action}` | Keterangan |
| :--- | :---: | :---: | :---: | :--- |
| **`SUPER_ADMIN`** | **Diizinkan** | **Diizinkan** | **Diizinkan** | Kontrol penuh Start / Stop / Restart container Docker dalam *allowlist* |
| **`ADMIN_LTMNU`** | Ditolak (Redirect `/dashboard`) | Ditolak (`403`) | Ditolak (`403`) | Fokus pembinaan organisasi, direktori, verifikasi, & adopsi wilayah |
| **`OWNER` / `TREASURER` / `AUDITOR` / `STAFF`** | Ditolak (Redirect `/dashboard`) | Ditolak (`403`) | Ditolak (`403`) | Fokus penuh pada otonomi keuangan internal masjid/musholla |

---

## 2. Integrasi Docker Engine API via Unix Socket (`/var/run/docker.sock`)

Karena seluruh ekosistem `takmir-fund` dijalankan menggunakan Docker Compose (`deployments/docker-compose.services.yml`), container `api-gateway` berkomunikasi langsung dengan **Docker Engine REST API** melalui Unix Domain Socket tanpa perlu menginstal CLI `docker` di dalam image Go yang minimalis.

### A. Konfigurasi `deployments/docker-compose.services.yml` pada `api-gateway`
1. **Mount Docker Socket:** Tambahkan volume `/var/run/docker.sock:/var/run/docker.sock` pada service `api-gateway`.
2. **Environment Variables:**
   - `DOCKER_CONTROL_ENABLED=true`
   - `DOCKER_SOCKET_PATH=/var/run/docker.sock`
   - `DOCKER_COMPOSE_PROJECT=takmir-fund` (opsional untuk filter label `com.docker.compose.service`)
3. **Akses Socket:** Pastikan user proses `api-gateway` memiliki izin baca/tulis ke `/var/run/docker.sock` (melalui `group_add` GID grup `docker` di host atau konfigurasi socket proxy).

### B. Pemetaan Allowlist Service & Container (`Strict Self-Protection`)
Untuk mencegah *self-lockout* (mematikan gateway atau database yang membuat dashboard mati total), `api-gateway` menerapkan *allowlist* ketat menggunakan nama service Compose (`com.docker.compose.service`) maupun nama container:

| `serviceId` (API) | Nama Tampilan UI | Compose Service / Container Target | Port | `controllable` | Aturan Keamanan |
| :--- | :--- | :--- | :---: | :---: | :--- |
| `api-gateway` | API Gateway | `api-gateway` | `2000` | `false` | **Inti Terlindungi** (`403 PROTECTED_SERVICE`) |
| `tenant-iam-service` | Tenant & IAM Service | `tenant-iam-api` (+ `tenant-iam-worker`) | `2001` | `true` | Dapat di-Start / Stop / Restart oleh `SUPER_ADMIN` |
| `ledger-service` | Ledger ISAK 35 Service | `ledger-api` (+ `ledger-worker`) | `2002` | `true` | Dapat di-Start / Stop / Restart oleh `SUPER_ADMIN` |
| `donation-service` | Donation & QRIS Service | `donation-api` (+ `donation-worker`) | `2003` | `true` | Dapat di-Start / Stop / Restart oleh `SUPER_ADMIN` |
| `reporting-service` | Reporting & Prayer Service | `reporting-api` (+ `reporting-worker`) | `2004` | `true` | Dapat di-Start / Stop / Restart oleh `SUPER_ADMIN` |
| `audit-notif-service` | Audit & Notification Service | `audit-notif-api` (+ `audit-notif-worker`) | `2005` | `true` | Dapat di-Start / Stop / Restart oleh `SUPER_ADMIN` |
| `postgres` / `redis` / `nats` | Infrastruktur Data & Event | `postgres`, `redis`, `nats` | — | `false` | **Inti Terlindungi** (`403 PROTECTED_SERVICE`) |

### C. Mekanisme Resolusi & Eksekusi Container di Go (`net.Dial("unix", "/var/run/docker.sock")`)
1. **Inspeksi State Container Asli:** `GET http://docker/containers/json?all=true` dengan filter label `com.docker.compose.service` (atau pencocokan nama container) untuk membaca `State` asli Docker (`running`, `exited`, `restarting`, `paused`) dan `Status` uptime Docker (misal `"Up 3 hours"`).
2. **Eksekusi Siklus Container:**
   - **Start:** `POST http://docker/containers/{id}/start` (menghidupkan container `exited` / `created`).
   - **Stop:** `POST http://docker/containers/{id}/stop?t=10` (mengirim `SIGTERM` *graceful shutdown* 10 detik ke microservice Go sebelum container berhenti).
   - **Restart:** `POST http://docker/containers/{id}/restart?t=10` (*graceful restart* container API beserta pasangan worker-nya bila ada).
3. **Fast-Fail Circuit Breaker saat Container `exited`:** Ketika container berstatus `STOPPED` (`exited`), `api-gateway` langsung mengembalikan `503 SERVICE_CONTAINER_STOPPED` (*"Container layanan sedang dihentikan oleh Super Admin"*) tanpa membuat client menunggu connection timeout.

---

## 3. Standar Kontrak Payload Kesehatan Sistem (`GET /api/v1/system/health`)

```json
{
  "success": true,
  "data": {
    "healthy_count": 6,
    "total_count": 6,
    "average_latency_ms": 14,
    "rls_status": "ACTIVE",
    "docker_connected": true,
    "checked_at": "2026-12-19T01:25:00Z",
    "services": [
      {
        "id": "api-gateway",
        "name": "API Gateway",
        "container_name": "takmir-fund-api-gateway-1",
        "port": 2000,
        "status": "HEALTHY",
        "container_state": "running",
        "uptime": "Up 4 hours",
        "latency_ms": 1,
        "controllable": false,
        "protected_reason": "Gateway utama tidak dapat dihentikan dari dashboard"
      },
      {
        "id": "ledger-service",
        "name": "Ledger ISAK 35 Service",
        "container_name": "takmir-fund-ledger-api-1",
        "port": 2002,
        "status": "STOPPED",
        "container_state": "exited",
        "uptime": "Exited (0) 2 minutes ago",
        "latency_ms": 0,
        "controllable": true
      }
    ]
  }
}
```

### Pemetaan Status Visual (`StatusPill`)
| State Docker + Probe `/readyz` | Status Terstandar UI | Warna `StatusPill` | Label Tampilan |
| :--- | :--- | :---: | :--- |
| `running` + `/readyz` HTTP `200` | `HEALTHY` | `emerald` | `Running (Sehat)` |
| `restarting` atau `/readyz` lambat/5xx saat `running` | `DEGRADED` | `amber` | `Degraded / Starting` |
| `exited` / `created` / `paused` | `STOPPED` | `slate` / `red` | `Container Stopped` |
| Container hilang / crash loop (`dead`) | `DOWN` | `red` | `Down (Error)` |

---

## 4. Pedoman UI & Pengalaman Pengguna (`MonitoringView.tsx`)

1. **100% Primitif `src/shared-ui/components/*`:** Gunakan `Card`, `Table`, `StatusPill`, `Badge`, `Button`, `Modal`, dan `Skeleton`.
2. **Kolom Tabel Monitoring:** `Layanan & Container`, `Port`, `Status Container`, `Uptime Docker`, `Latensi`, dan `Kontrol Docker`.
3. **Tombol Kontrol Kontekstual:**
   - Jika `controllable === false`: tampilkan `<Badge color="secondary" variant="soft">Inti Terlindungi</Badge>`.
   - Jika `status === "STOPPED"` (`container_state === "exited"`): tampilkan tombol hijau **Start Container** (`Play`).
   - Jika `status === "HEALTHY"` atau `"DEGRADED"`: tampilkan tombol **Restart** (`RotateCw`) dan tombol merah **Stop** (`Square`) dengan `Modal` konfirmasi wajib sebelum eksekusi.