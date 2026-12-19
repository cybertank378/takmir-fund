# API Contract Specification (API.md)

Kontrak resmi REST API (eksternal melalui API Gateway) dan gRPC (internal antar-service).

---

## 1. Konvensi Umum REST API
- **Base URL:** `https://api.masjidfin.id/api/v1` (atau `https://<slug>.masjidfin.id/api/v1`)
- **Headers Wajib:**
  - `Authorization: Bearer <jwt_access_token>` (kecuali endpoint publik `/public/*` dan `/auth/*`)
  - `X-Tenant-ID: <uuid>` (diinjeksi otomatis oleh API Gateway dari subdomain/JWT)
  - `Idempotency-Key: <uuid_v4>` (WAJIB untuk semua `POST` mutasi keuangan)
- **Format Nominal:** Integer Rupiah (`int64`), contoh `150000` berarti Rp 150.000.

### Standar Response Envelope
**Sukses:**
```json
{
  "success": true,
  "data": { ... },
  "meta": {
    "request_id": "req_01JABC...",
    "pagination": { "page": 1, "limit": 20, "total": 145 }
  }
}
```

**Error:**
```json
{
  "success": false,
  "error": {
    "code": "LEDGER_UNBALANCED_JOURNAL",
    "message": "Total debit dan kredit tidak seimbang.",
    "details": []
  },
  "meta": { "request_id": "req_01JABC..." }
}
```

---

## 2. Daftar Endpoint Utama

### A. Tenant & IAM (`tenant-iam-service`)
| Method | Endpoint | Auth | Deskripsi |
| :--- | :--- | :--- | :--- |
| `POST` | `/auth/register-tenant` | Publik | Registrasi masjid baru + akun Ketua DKM |
| `POST` | `/auth/login` | Publik | Login email/HP, mengembalikan Access & Refresh Token |
| `POST` | `/auth/refresh` | Publik | Rotasi Refresh Token |
| `GET` | `/tenants/me` | JWT | Profil masjid & konfigurasi (`approval_threshold`, dll.) |
| `POST` | `/tenants/members` | OWNER | Undang Bendahara/Pengawas baru |

### B. Ledger & Accounting (`ledger-service`)
| Method | Endpoint | Role | Deskripsi |
| :--- | :--- | :--- | :--- |
| `GET` | `/ledger/funds` | All Member | Daftar Dana (Operasional, Zakat, Pembangunan, dll.) |
| `GET` | `/ledger/accounts` | All Member | Daftar Chart of Accounts (COA) |
| `POST` | `/ledger/transactions/income` | OWNER, TREASURER | Catat pemasukan (sederhana -> auto double-entry) |
| `POST` | `/ledger/transactions/expense` | OWNER, TREASURER | Catat pengeluaran (cek `approval_threshold`) |
| `POST` | `/ledger/transactions/transfer` | OWNER, TREASURER | Mutasi antar Kas/Bank dalam dana yang sama |
| `POST` | `/ledger/journals/{id}/approve` | OWNER | Menyetujui pengeluaran berstatus `PENDING_APPROVAL` |
| `POST` | `/ledger/journals/{id}/reverse` | OWNER, TREASURER | Membuat jurnal pembalik untuk koreksi |
| `POST` | `/ledger/periods/close` | OWNER | Tutup buku bulanan/tahunan |

#### Contoh Payload: `POST /api/v1/ledger/transactions/income`
```json
{
  "transaction_date": "2026-12-18",
  "fund_id": "0193f1a0-1111-7000-8000-000000000001",
  "cash_account_id": "0193f1a0-2222-7000-8000-000000000010",
  "revenue_account_id": "0193f1a0-3333-7000-8000-000000000041",
  "amount": 3450000,
  "description": "Infaq Kotak Amal Sholat Jumat",
  "receipt_url": "https://cdn.masjidfin.id/receipts/2026/12/jumat-18.jpg"
}
```

### C. Donation & Payment (`donation-service`)
| Method | Endpoint | Auth | Deskripsi |
| :--- | :--- | :--- | :--- |
| `POST` | `/donations/campaigns` | OWNER, TREASURER | Buat kampanye donasi |
| `POST` | `/public/{slug}/donations` | Publik | Inisiasi donasi QRIS/VA |
| `POST` | `/webhooks/payments/{provider}` | Signature | Webhook dari Xendit/Midtrans |

### D. Reporting & Public Transparency (`reporting-service`)
| Method | Endpoint | Auth | Deskripsi |
| :--- | :--- | :--- | :--- |
| `GET` | `/reports/weekly-friday` | All Member | Laporan kas mingguan untuk pengumuman Jumat |
| `GET` | `/reports/isak35/financial-position` | All Member | Laporan Posisi Keuangan (Neraca ISAK 35) |
| `GET` | `/reports/isak35/comprehensive-income` | All Member | Laporan Penghasilan Komprehensif (ISAK 35) |
| `GET` | `/public/{slug}/tv-summary` | Publik | Data ringkas real-time untuk Layar TV Masjid |

---

## 3. Kontrak gRPC Internal (`api/proto/`)
- `tenant.v1.TenantService`:
  - `GetTenantConfig(GetTenantConfigRequest) returns (TenantConfigResponse)`
  - `VerifyMembership(VerifyMembershipRequest) returns (VerifyMembershipResponse)`
- `ledger.v1.LedgerService`:
  - `GetFundSummary(GetFundSummaryRequest) returns (FundSummaryResponse)`
