# System Requirements Specification (REQUIREMENT.md)

Dokumen ini merinci kebutuhan fungsional (*Functional Requirements*) dan non-fungsional (*Non-Functional Requirements*) untuk Backend Golang Microservices MasjidFin SaaS.

---

## 1. Functional Requirements (FR)

### FR-01: Manajemen Tenant & Langganan (`tenant-iam-service`)
- **FR-01.1:** Sistem harus dapat mendaftarkan tenant masjid baru dengan `slug` unik (alphanumeric, lowercase, hyphen) untuk subdomain.
- **FR-01.2:** Saat tenant dibuat, sistem harus memicu event `TenantCreated` agar `ledger-service` otomatis membuat Chart of Accounts (COA) standar ISAK 35 dan kategori dana default.
- **FR-01.3:** Sistem mendukung paket langganan (`FREE_MUSHOLLA`, `PRO_MASJID`, `ENTERPRISE`) dengan pembatasan fitur/kuota (misal: jumlah user DKM, fitur custom domain, integrasi WA).
- **FR-01.4:** Sistem mendukung autentikasi berbasis JWT (Access Token berumur 15 menit + Refresh Token rotasi berumur 7 hari).
- **FR-01.5:** Satu akun pengguna (email/HP) dapat tergabung di lebih dari satu masjid dengan role yang berbeda di tiap masjid.

### FR-02: Chart of Accounts & Dana (`ledger-service`)
- **FR-02.1:** Mendukung 5 tipe akun standar: `ASSET`, `LIABILITY`, `NET_ASSET`, `REVENUE`, `EXPENSE`.
- **FR-02.2:** Setiap akun pendapatan, beban, dan aset neto wajib terasosiasi dengan klasifikasi pembatasan dana ISAK 35: `UNRESTRICTED` (Tanpa Pembatasan) atau `RESTRICTED` (Dengan Pembatasan, misal Zakat, Wakaf, Pembangunan).
- **FR-02.3:** Bendahara dapat menambah sub-akun baru, namun tidak boleh menghapus akun yang sudah memiliki histori transaksi (hanya boleh menonaktifkan / `is_active = false`).

### FR-03: Pencatatan Jurnal & Transaksi (`ledger-service`)
- **FR-03.1:** Setiap transaksi finansial harus tersimpan sebagai *Journal Entry* yang terdiri dari minimal 2 *Journal Lines* dengan aturan `SUM(debit) == SUM(credit)` dan `amount > 0`.
- **FR-03.2:** Validasi larangan lintas dana yang tidak sah: Pengeluaran untuk program dana terikat (misal: santunan yatim) tidak boleh melampaui saldo dana terikat tersebut kecuali secara eksplisit dicatat sebagai subsidi dari dana tidak terikat.
- **FR-03.3:** Mendukung alur *Approval* untuk pengeluaran: jika nominal >= `approval_threshold` tenant, status awal jurnal adalah `PENDING_APPROVAL` dan belum mempengaruhi saldo hingga disetujui Ketua DKM (`POSTED`).
- **FR-03.4:** Koreksi transaksi berstatus `POSTED` wajib dilakukan melalui endpoint `POST /journals/{id}/reverse` yang membuat jurnal pembalik otomatis dan menautkan `reversed_entry_id`.
- **FR-03.5:** Mendukung fitur *Period Closing* (Tutup Buku Bulanan/Tahunan): transaksi dengan tanggal `<= closed_until_date` ditolak untuk mencegah perubahan historis laporan yang sudah diumumkan.

### FR-04: Donasi Digital & Payment Gateway (`donation-service`)
- **FR-04.1:** Pengurus dapat membuat kampanye donasi dengan target nominal, batas waktu, dan tautan ke `fund_id` (Dana Terikat/Tidak Terikat).
- **FR-04.2:** Mendukung pembuatan transaksi pembayaran QRIS dan Virtual Account melalui adapter Payment Gateway (Midtrans / Xendit).
- **FR-04.3:** Menerima webhook status pembayaran, memvalidasi *cryptographic signature*, memastikan idempotency, dan menerbitkan event `DonationPaid` ke NATS JetStream.

### FR-05: Pelaporan & Transparansi (`reporting-service`)
- **FR-05.1:** Menyediakan Laporan Ringkas Jumat (Saldo Awal Pekan, Total Pemasukan, Total Pengeluaran, Saldo Akhir per Dana).
- **FR-05.2:** Menyediakan Laporan Posisi Keuangan (Neraca) dan Laporan Penghasilan Komprehensif sesuai format ISAK 35.
- **FR-05.3:** Menyediakan endpoint publik ber-cache untuk TV Display Masjid (tanpa autentikasi user, hanya berdasarkan `tenant_slug` + toggle `is_public_transparency_enabled`).
- **FR-05.4:** Menyediakan export laporan dalam format PDF dan Excel (`.xlsx`).

### FR-06: Audit Trail & Notifikasi (`audit-notif-service`)
- **FR-06.1:** Merekam setiap mutasi data sensitif (transaksi, approval, perubahan role, tutup buku) dalam tabel *append-only* yang menyimpan `actor_id`, `action`, `resource_id`, `before_state`, `after_state`, `ip_address`, dan `timestamp`.
- **FR-06.2:** Mengirim notifikasi asinkron (WhatsApp API / Email) untuk bukti donasi, permintaan approval pengeluaran, dan ringkasan mingguan.

---

## 2. Non-Functional Requirements (NFR)

| Kategori | Requirement | Target Metrik |
| :--- | :--- | :--- |
| **Multi-Tenancy** | Isolasi data mutlak antar masjid di level aplikasi & database (PostgreSQL RLS). | 0 kebocoran data lintas-tenant. |
| **Konsistensi Finansial** | ACID transaction di dalam `ledger-service`; Transactional Outbox Pattern untuk event lintas-service. | 100% *eventually consistent* tanpa kehilangan event pembayaran. |
| **Performa API** | Latensi respons endpoint transaksi & dashboard pada beban normal. | P95 < 250ms (write), P95 < 100ms (read/TV display). |
| **Skalabilitas** | Setiap microservice bersifat *stateless* dan dapat di-scale secara horizontal. | Mendukung hingga 5.000 tenant masjid aktif & lonjakan donasi Ramadan (10x traffic normal). |
| **Ketersediaan (Availability)** | Uptime sistem utama terutama pada hari Jumat dan bulan Ramadan. | >= 99.9% uptime. |
| **Backup & Recovery** | Automated Point-in-Time Recovery (PITR) PostgreSQL harian. | RPO <= 5 menit, RTO <= 1 jam. |
| **Observability** | Structured JSON logging, Distributed Tracing (OpenTelemetry), dan Prometheus metrics. | 100% request memiliki `X-Request-ID` & `trace_id`. |
| **Kepatuhan Data** | Perlindungan data pribadi donatur (UU PDP Indonesia). | Enkripsi PII sensitif saat transit (TLS 1.3) & *at rest* (AES-256). |
