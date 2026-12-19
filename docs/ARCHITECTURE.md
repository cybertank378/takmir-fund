# System Architecture (ARCHITECTURE.md)

Dokumen ini menjelaskan topologi microservices, batas tanggung jawab antar-service, pola komunikasi, dan struktur folder standar untuk repositori Golang.

---

## 1. Diagram Arsitektur Tingkat Tinggi

```mermaid
flowchart LR
    Client["Next.js Web / TV Display"] -->|HTTPS + Subdomain| GW["API Gateway (Traefik/Go)"]
    PG["Payment Gateway (Xendit/Midtrans)"] -->|HTTPS Webhook| GW

    GW -->|REST/gRPC| IAM["tenant-iam-service"]
    GW -->|REST/gRPC| LED["ledger-service"]
    GW -->|REST/gRPC| DON["donation-service"]
    GW -->|REST/gRPC| REP["reporting-service"]

    IAM --- DB1[("tenant_iam_db")]
    LED --- DB2[("ledger_db")]
    DON --- DB3[("donation_db")]
    REP --- DB4[("reporting_db")]
    AUD["audit-notif-service"] --- DB5[("audit_db")]

    IAM <-->|gRPC| LED
    DON -->|Event: DonationPaid| NATS[["NATS JetStream"]]
    IAM -->|Event: TenantCreated| NATS
    LED -->|Event: JournalPosted| NATS
    NATS -->|Consume| LED
    NATS -->|Consume| REP
    NATS -->|Consume| AUD
```

---

## 2. Pola Komunikasi & Konsistensi Data

### 2.1. Komunikasi Sinkron (gRPC)
Digunakan hanya untuk kebutuhan validasi/lookup cepat yang memerlukan respons langsung:
- `donation-service` -> `tenant-iam-service`: Memvalidasi status aktif tenant & konfigurasi payment gateway.
- `ledger-service` -> `tenant-iam-service`: Mengambil nilai `approval_threshold` tenant (dengan cache Redis TTL 5 menit).

### 2.2. Komunikasi Asinkron (NATS JetStream + Transactional Outbox)
Untuk menjaga konsistensi lintas-service tanpa *distributed transaction (2PC)*:
1. Saat `donation-service` mengubah status donasi menjadi `PAID`, ia menulis record ke tabel `outbox_events` dalam **transaksi PostgreSQL yang sama**.
2. Worker outbox membaca tabel `outbox_events` dan mempublikasikan pesan ke NATS JetStream dengan subject `masjidfin.donation.paid`.
3. `ledger-service` mengonsumsi event tersebut dengan `idempotency_key = "donation:" + donation_id` untuk mencatat jurnal otomatis.
4. Setelah sukses, `ledger-service` mempublikasikan `masjidfin.ledger.journal_posted` yang dikonsumsi oleh `reporting-service` (update materialized balance) dan `audit-notif-service` (catat log & kirim WA).

---

## 3. Struktur Folder Monorepo Golang

Menggunakan **Go Workspace (`go.work`)** agar shared package (`pkg/`) mudah digunakan tanpa memaksa tight coupling antar domain service.

```text
masjidfin-backend/
├── AGENTS.md
├── README.md
├── Makefile
├── go.work
├── docs/                           # Seluruh dokumentasi arsitektur & PRD
├── api/
│   ├── proto/                      # Kontrak Protobuf (.proto) & hasil generate
│   └── openapi/                    # Spesifikasi OpenAPI 3.1 (Swagger)
├── deployments/
│   ├── docker-compose.dev.yml
│   └── k8s/                        # Helm charts / manifests
├── pkg/                            # Shared technical libraries (BUKAN business logic!)
│   ├── tenantctx/                  # Helper context tenant_id & user_id
│   ├── database/                   # pgxpool wrapper & RLS TxManager
│   ├── messaging/                  # NATS JetStream publisher/consumer & Outbox
│   ├── logger/                     # slog JSON logger dengan trace_id
│   └── middleware/                 # JWT Auth, Tenant Resolver, Rate Limiter
└── services/
    ├── tenant-iam-service/
    ├── ledger-service/
    ├── donation-service/
    ├── reporting-service/
    └── audit-notif-service/
```

---

## 4. Struktur Internal per Service (Hexagonal / Clean Architecture)

Setiap folder di bawah `services/<service-name>/` WAJIB mengikuti struktur seragam berikut:

```text
services/ledger-service/
├── cmd/
│   ├── api/main.go                 # Entrypoint HTTP/gRPC server
│   └── worker/main.go              # Entrypoint NATS consumer & Outbox relay
├── migrations/                     # File SQL migrasi (0001_init.up.sql, dst.)
└── internal/
    ├── domain/                     # Pure Go (TANPA import DB/HTTP/Framework)
    │   ├── entity/                 # JournalEntry, Account, Fund
    │   ├── valueobject/            # Money (int64), RestrictionType
    │   ├── service/                # Domain service (BalanceValidator)
    │   └── errors.go               # Sentinel domain errors
    ├── application/                # Use Cases & Port Interfaces
    │   ├── port/                   # Repository & EventPublisher interfaces
    │   └── usecase/                # RecordIncome, RecordExpense, ReverseJournal
    ├── adapter/
    │   ├── inbound/
    │   │   ├── http/               # REST handlers & DTOs
    │   │   ├── grpc/               # gRPC server implementation
    │   │   └── event/              # NATS JetStream consumers
    │   └── outbound/
    │       ├── postgres/           # Implementasi Repository via pgx
    │       └── nats/               # Implementasi EventPublisher
    └── config/                     # Env config loader
```
