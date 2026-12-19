# Product Requirements Document (PRD)
**Nama Produk:** MasjidFin SaaS (Sistem Manajemen Keuangan Masjid & Musholla Multi-Tenant)  
**Versi:** 1.0 (MVP)  
**Target Platform:** Backend Golang Microservices + Frontend Next.js (Web & TV Display)

---

## 1. Latar Belakang & Tujuan Produk
Banyak masjid dan musholla di Indonesia masih mencatat keuangan menggunakan buku tulis atau spreadsheet sederhana yang rawan hilang, sulit diaudit, rentan tercampur antara dana operasional dengan dana terikat (seperti zakat, wakaf, atau pembangunan), serta kurang transparan bagi jamaah.

**Tujuan Produk:**
1. Menyediakan platform SaaS siap pakai bagi DKM (Dewan Kemakmuran Masjid) untuk mencatat pemasukan dan pengeluaran secara akurat menggunakan prinsip **Double-Entry** yang disederhanakan pada sisi UI.
2. Memastikan kepatuhan terhadap standar pelaporan nirlaba **ISAK 35** (pemisahan aset neto tanpa pembatasan dan dengan pembatasan).
3. Meningkatkan kepercayaan jamaah melalui **halaman transparansi publik** dan **mode layar TV masjid** secara *real-time*.
4. Mempermudah penerimaan infaq/sedekah digital melalui QRIS dan Virtual Account yang otomatis tercatat ke buku besar.

---

## 2. Target Pengguna & Persona (RBAC)
| Role | Deskripsi | Hak Akses Utama |
| :--- | :--- | :--- |
| **Platform Super Admin** | Pengelola SaaS MasjidFin | Manajemen tenant, monitoring kuota/langganan, suspend tenant. |
| **Ketua DKM (Tenant Owner)** | Penanggung jawab tertinggi masjid | Mengatur profil masjid, menambah pengurus, approve pengeluaran di atas limit, melihat semua laporan & audit log. |
| **Bendahara** | Pengelola keuangan harian | Input pemasukan (kotak amal, transfer), input pengeluaran + upload bukti kwitansi, buat jurnal pembalik, tutup buku bulanan. |
| **Pengawas / Auditor Internal** | Tim verifikasi / tokoh jamaah | *Read-only* seluruh transaksi, bukti kwitansi, dan audit log; dapat memberikan catatan/flag pemeriksaan. |
| **Jamaah / Publik** | Masyarakat umum & donatur | Melihat ringkasan saldo publik, laporan mingguan (Jumat), melakukan donasi QRIS, melihat layar TV masjid. |

---

## 3. Ruang Lingkup Fitur (Scope)

### 3.1. In-Scope (MVP — Fase 1 & 2)
1. **Onboarding & Manajemen Tenant:**
   - Pendaftaran masjid baru (otomatis membuat subdomain `<slug>.masjidfin.id` dan seeding Chart of Accounts default masjid).
   - Manajemen pengurus (undang via email/WhatsApp) dan penetapan role.
2. **Manajemen Dana & Akun (COA ISAK 35):**
   - Pemisahan kategori dana: *Dana Operasional (Tidak Terikat)*, *Dana Zakat*, *Dana Pembangunan*, *Dana Yatim & Dhuafa*, *Dana Kurban*, *Dana Wakaf*.
   - Akun Kas (Kas Tunai Bendahara, Kas Kotak Amal) & Bank (BSI, Muamalat, dll.).
3. **Pencatatan Transaksi Keuangan:**
   - Form sederhana untuk Bendahara ("Catat Pemasukan", "Catat Pengeluaran", "Transfer Antar Kas/Bank") yang di belakang layar otomatis membentuk Jurnal Double-Entry.
   - Wajib lampiran bukti foto kwitansi/nota untuk pengeluaran di atas ambang batas tertentu (konfigurasi per masjid).
   - Fitur **Koreksi / Reversal** (tidak ada hapus permanen untuk transaksi yang sudah diposting).
   - Mekanisme **Approval Pengeluaran** (opsional per tenant, misal pengeluaran > Rp 5.000.000 butuh persetujuan Ketua DKM).
4. **Donasi Online & QRIS:**
   - Pembuatan kampanye donasi (misal: "Renovasi Tempat Wudhu").
   - Pembayaran via QRIS / VA melalui Payment Gateway (Xendit/Midtrans).
   - Auto-posting jurnal saat pembayaran sukses (`PAID`).
5. **Pelaporan & Transparansi:**
   - Laporan Kas Mingguan (format siap baca untuk pengumuman Sholat Jumat).
   - Laporan Aktivitas / Penghasilan Komprehensif & Posisi Keuangan (ISAK 35).
   - Endpoint publik untuk **Mode TV Masjid** (saldo terkini, grafik pemasukan/pengeluaran bulan ini, QRIS donasi).
   - Export PDF & Excel.
6. **Audit Trail & Notifikasi:**
   - Log setiap transaksi, approval, dan perubahan pengaturan.
   - Notifikasi WhatsApp/Email bukti donasi kepada donatur & rekap harian/mingguan kepada Ketua DKM.

### 3.2. Out-of-Scope (Pasca-MVP / V2)
- Manajemen Aset Tetap & Penyusutan otomatis (inventaris karpet, AC, sound system).
- Penjadwalan Imam/Khatib & manajemen kegiatan kajian.
- Manajemen distribusi daging kurban berbasis kupon QR.
- Aplikasi mobile native (iOS/Android).

---

## 4. Alur Pengguna Utama (Core User Flows)

### Alur A: Pencatatan Kotak Amal Jumat
1. Bendahara login ke dashboard `al-ikhlas.masjidfin.id`.
2. Memilih menu **Catat Pemasukan** -> Jenis Dana: `Infaq Operasional (Tidak Terikat)` -> Akun Tujuan: `Kas Tunai` -> Nominal: `Rp 3.450.000` -> Upload foto berita acara penghitungan kotak amal.
3. Backend (`ledger-service`) memvalidasi tenant & role, membuat `journal_entry` (Debit: Kas Tunai Rp 3.450.000, Kredit: Pendapatan Infaq Jumat Rp 3.450.000).
4. Event `JournalPosted` dikirim ke NATS -> `reporting-service` memperbarui saldo tampilan TV masjid secara otomatis dalam < 2 detik -> `audit-notif-service` mencatat log & mengirim ringkasan ke Ketua DKM.

### Alur B: Donasi QRIS Jamaah
1. Jamaah membuka `al-ikhlas.masjidfin.id/donasi` atau scan QR di TV masjid.
2. Memilih program "Pembangunan Menara", mengisi nominal Rp 100.000 & nomor WA (opsional).
3. `donation-service` membuat invoice ke Payment Gateway dan mengembalikan QRIS string.
4. Jamaah membayar -> Payment Gateway mengirim webhook ke `donation-service`.
5. `donation-service` memverifikasi signature & idempotency, menandai donasi `PAID`, lalu mempublikasikan event `DonationPaid`.
6. `ledger-service` menerima event dan mencatat jurnal otomatis (Debit: Piutang/Bank Payment Gateway, Kredit: Pendapatan Dana Terikat Pembangunan).
7. `audit-notif-service` mengirim kuitansi digital ke WhatsApp jamaah.

---

## 5. Metrik Keberhasilan (KPI)
- **Akurasi Data:** 0 selisih (*imbalance*) antara total debit dan total kredit pada seluruh tenant.
- **Keamanan Tenant:** 0 insiden kebocoran data antar masjid (*cross-tenant data leak*).
- **Kecepatan Laporan:** Pembuatan laporan bulanan ISAK 35 < 2 detik untuk masjid dengan 10.000 transaksi/tahun.
- **Adopsi Transparansi:** Minimal 70% tenant aktif mengaktifkan halaman laporan publik atau TV Display.
