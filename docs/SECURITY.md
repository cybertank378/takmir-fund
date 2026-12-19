# Security Architecture & Guidelines (SECURITY.md)

Sistem ini mengelola dana umat dan data keuangan banyak masjid secara bersamaan. Keamanan dan isolasi data adalah prioritas nomor satu.

---

## 1. Isolasi Multi-Tenant (Defense in Depth)
Kita menerapkan **3 lapis isolasi tenant**:
1. **Lapis 1 — API Gateway & JWT:** Subdomain/header `X-Tenant-ID` dicocokkan dengan klaim `tenant_id` di dalam JWT yang ditandatangani secara kriptografis (EdDSA / RS256). Jika tidak cocok -> `403 Forbidden`.
2. **Lapis 2 — Application Context:** Middleware Go mengekstrak `tenant_id` ke `context.Context`. Repository menolak eksekusi jika `tenant_id` kosong.
3. **Lapis 3 — Database (PostgreSQL RLS):** Setiap transaksi menjalankan `SELECT set_config('app.current_tenant', $1, true)`. Koneksi menggunakan role non-superuser `app_user` dengan `FORCE ROW LEVEL SECURITY`.

---

## 2. Autentikasi & Otorisasi (IAM)
- **Password Hashing:** Wajib menggunakan **Argon2id** (bukan MD5, SHA256, atau bcrypt lawas).
- **JWT Strategy:**
  - Access Token: TTL 15 menit, algoritma **Ed25519 (EdDSA)** atau **RS256** (asymmetric keys agar service lain cukup memvalidasi menggunakan Public Key JWKS).
  - Refresh Token: Disimpan dalam bentuk hash (SHA-256) di DB/Redis dengan mekanisme *Refresh Token Rotation* & deteksi *reuse*.
- **RBAC Enforcement:** Setiap endpoint mutasi wajib melewati middleware `RequireRoles(RoleOwner, RoleTreasurer)`.

---

## 3. Keamanan Finansial & Webhook
- **Webhook Signature Verification:** Setiap request ke `/webhooks/payments/{provider}` WAJIB diverifikasi HMAC-SHA256 / Callback Token menggunakan *constant-time comparison* (`crypto/subtle.ConstantTimeCompare`).
- **Immutability:** Trigger PostgreSQL + pembatasan hak akses SQL mencegah `UPDATE`/`DELETE` pada jurnal `POSTED` dan tabel `audit_logs`.
- **Upload Bukti Kwitansi:** File gambar/PDF di-upload melalui **Pre-signed URL** ke Object Storage (S3/R2/MinIO) dengan validasi MIME type, batas ukuran maksimal 5MB, dan isolasi prefix path `/{tenant_id}/receipts/...`.

---

## 4. Perlindungan Infrastruktur & API (OWASP API Top 10)
- **Rate Limiting:**
  - Endpoint Auth (`/login`, `/register`): max 10 req/menit per IP.
  - Endpoint Publik (`/public/*`): max 60 req/menit per IP + caching Redis/CDN.
- **SQL Injection Prevention:** Wajib menggunakan parameterized query (`$1, $2`) via `pgx/v5`. Dilarang melakukan string concatenation pada query SQL.
- **Secrets Management:** Dilarang keras menaruh API key, DB password, atau private key di kode atau Git. Gunakan Vault / AWS Secrets Manager / Kubernetes Secrets di produksi.
- **PII Protection:** Nomor HP dan email donatur tidak boleh muncul di log aplikasi (`slog` harus menyamarkan/masking field sensitif).
- **Internal Service Auth:** Komunikasi gRPC antar-service di produksi wajib menggunakan **mTLS** (melalui service mesh seperti Linkerd/Istio atau sertifikat internal).

---

## 5. Checklist Security Sebelum Rilis Produksi
- [x] Integration test cross-tenant: User Masjid A mencoba akses/update `journal_id` milik Masjid B -> Wajib gagal (`404`/`403`) dan 0 rows affected di DB (`tests/security/e2e_security_test.go` + `ledger_integration_test.go`).
- [x] Uji replay attack pada webhook Payment Gateway -> Wajib diabaikan oleh `idempotency_key` (`tests/security/e2e_security_test.go` + `TestConcurrentWebhookRaceCondition`).
- [x] Dependency vulnerability scan (`govulncheck ./...`): `golang.org/x/net` di-upgrade ke `v0.64.0` (0 celah modul pihak ketiga); pastikan image CI/produksi menggunakan toolchain Go `1.26.12+` (di Dockerfile `golang:1.26-alpine` otomatis menarik patch terbaru).
