# Project Roadmap & Planning (PLANNING.md)

Rencana eksekusi bertahap untuk membangun Backend Golang Microservices MasjidFin SaaS dari nol hingga siap produksi (estimasi 12 minggu untuk tim 2–3 engineer, atau dipercepat dengan bantuan AI Agent).

---

## Ringkasan Timeline

| Fase | Fokus Utama | Durasi | Deliverable Utama |
| :--- | :--- | :--- | :--- |
| **Fase 0** | Foundation & Shared Kernel | Minggu 1 | Monorepo `go.work`, Docker Compose, `pkg/database` (RLS TxManager), `pkg/messaging` (NATS), CI/CD Lint & Test. |
| **Fase 1** | Tenant & IAM Service | Minggu 2–3 | Registrasi Masjid, Subdomain Resolver, JWT EdDSA, RBAC, Event `TenantCreated`. |
| **Fase 2** | Ledger & Accounting Service (Core) | Minggu 4–6 | COA Seeder ISAK 35, Double-Entry Engine, Pemasukan/Pengeluaran/Transfer, Approval, Reversal, Tutup Buku. |
| **Fase 3** | Donation & Payment Service | Minggu 7–8 | Kampanye Donasi, Adapter QRIS/VA (Xendit/Midtrans), Webhook Idempotent, Integrasi Event `DonationPaid` -> Ledger. |
| **Fase 4** | Reporting (CQRS) & Audit/Notif | Minggu 9–10 | Laporan Jumat, Neraca & Aktivitas ISAK 35, Endpoint TV Display, Export PDF/Excel, Audit Log & Notif WA. |
| **Fase 5** | Hardening, Security & Launch | Minggu 11–12 | Penetration test isolasi RLS, Load testing (simulasi Ramadan), Observability Dashboard, Production Deploy. |

---

## Strategi Mitigasi Risiko
1. **Kompleksitas Microservices di Awal:** Mulai dengan satu monorepo `go.work` dan satu `docker-compose.dev.yml` agar pengalaman developer tetap cepat, namun batas database dan kontrak gRPC/NATS tetap terpisah sejak hari pertama.
2. **Validasi Akuntansi ISAK 35:** Lakukan review template Chart of Accounts (COA) bersama 2–3 bendahara masjid lokal pada akhir Fase 2 sebelum masuk ke pembuatan laporan di Fase 4.
