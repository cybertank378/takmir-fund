# Design System & UI/UX Guidelines (DESIGN.md)

Panduan konsistensi visual untuk Frontend **Next.js (Hexagonal DDD)** dan **Mode Layar TV Transparansi Masjid**.

---

## 1. Filosofi Desain
- **Tenang, Amanah, & Terbaca Jelas:** Pengguna utama (Bendahara & Ketua DKM) sering kali berusia 35–65 tahun. Hindari antarmuka yang terlalu padat atau istilah akuntansi yang rumit di layar input.
- **Angka adalah Bintang Utama:** Seluruh nominal Rupiah wajib menggunakan font `tabular-nums` (angka sejajar vertikal) dan pemisah ribuan titik (`Rp 12.500.000`).

---

## 2. Palet Warna (Color Tokens)
Nuansa hijau zamrud (*Emerald*) yang modern dipadukan dengan warna netral hangat (*Slate/Stone*) untuk kenyamanan mata.

| Token | Hex | Penggunaan |
| :--- | :--- | :--- |
| `--color-primary-600` | `#059669` | Aksi utama (Tombol Simpan, Navigasi Aktif, Aksen Masjid) |
| `--color-primary-800` | `#065F46` | Header utama, Mode TV Background Accent |
| `--color-secondary-500` | `#D97706` | Aksen emas halus (Dana Wakaf/Zakat, Badge Pending Approval) |
| `--color-bg-canvas` | `#F8FAFC` | Latar belakang halaman dashboard |
| `--color-bg-surface` | `#FFFFFF` | Kartu (Card), Tabel, Modal |
| `--color-text-primary` | `#0F172A` | Teks utama & nominal besar |
| `--color-text-muted` | `#64748B` | Label sekunder, tanggal, deskripsi |
| `--color-income` | `#16A34A` | Pemasukan / Saldo positif |
| `--color-expense` | `#DC2626` | Pengeluaran / Reversal |
| `--color-border` | `#E2E8F0` | Garis pemisah tabel & input |

---

## 3. Tipografi & Spacing
- **Font UI:** `Plus Jakarta Sans` (bersih, modern, sangat jelas untuk teks Bahasa Indonesia).
- **Font Angka / Ledger:** `JetBrains Mono` atau `Plus Jakarta Sans` dengan CSS `font-variant-numeric: tabular-nums`.
- **Skala Spacing:** Kelipatan 4px (`4, 8, 12, 16, 24, 32, 48`).
- **Radius Sudut:** `8px` untuk input & tombol, `12px` untuk kartu dashboard.

---

## 4. Pedoman Khusus Komponen

### A. Form Transaksi Bendahara
- Sembunyikan istilah "Debit/Kredit" pada form harian. Gunakan tab jelas: **[+ Pemasukan]**, **[- Pengeluaran]**, **[⇄ Pindah Buku]**.
- Tampilkan *badge* warna berbeda untuk **Dana Tidak Terikat** (Hijau lembut) vs **Dana Terikat** (Kuning/Amber lembut) agar bendahara selalu sadar sumber dana yang dipakai.

### B. Mode Layar TV Transparansi Masjid (`1920x1080` / 16:9)
- **Dark-Emerald High Contrast Theme** agar tidak menyilaukan mata jamaah di ruang sholat.
- Ukuran font nominal saldo minimal `48px–64px` agar terbaca dari jarak 5–8 meter.
- Layout 3 kolom: (1) Saldo per Jenis Dana, (2) 5 Transaksi Terakhir / Rekap Pekan Ini, (3) QRIS Donasi berukuran besar (`280x280px`) dengan instruksi singkat.
