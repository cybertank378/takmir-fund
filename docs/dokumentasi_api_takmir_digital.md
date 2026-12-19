# Dokumentasi Lengkap API — TakmirDigital LTMNU Kota Tangerang

Dokumen ini merangkum seluruh **60 file route (`82 HTTP endpoints`)** yang tersebar di **16 domain modul** pada direktori `src/app/api/`. Seluruh endpoint dibangun mengikuti arsitektur **Hexagonal / DDD** (`route.ts` → `_factory.ts` → `Controller` → `Service` → `UseCase` → `Repository`).

---

## 1. Konvensi Global API

| Aspek | Ketentuan |
| :--- | :--- |
| **Base URL** | Local Dev: `http://localhost:3006` · Docker/Prod: `http://localhost:4000` · Public: `NEXT_PUBLIC_APP_URL` (`https://takmirdigital.ltmnukotatangerang.com`) |
| **Autentikasi** | `HttpOnly` JWT Cookie (`takmir_session`) yang diverifikasi melalui `getAuthenticatedActor()` + validasi `sessionVersion`. |
| **CSRF / Origin** | Endpoint mutasi (`POST`, `PATCH`, `DELETE`) terproteksi `isAllowedMutationOrigin(request)` terhadap `NEXT_PUBLIC_APP_URL` / `AUTH_URL`. |
| **Cache Header** | Seluruh `/api/*` mengirim `Cache-Control: no-store, no-cache, must-revalidate, proxy-revalidate, max-age=0` (kecuali file/avatar streaming private). |
| **Format Sukses** | `{ "ok": true, "data": ... }` (atau stream biner untuk file/avatar/Excel/CSV). |
| **Format Error** | `{ "ok": false, "code": "ERROR_CODE", "message": "Pesan ramah pengguna", "fieldErrors"?: { ... } }` |

### Matriks Peran (RBAC)
- **`PUBLIC`**: Tanpa login.
- **`PENGURUS_MASJID`**: Terbatas pada data masjid miliknya (`actor.mosqueId`).
- **`ADMIN_LTMNU`**: Verifikasi lapangan, pengajuan publikasi/papanisasi, operasional wilayah Kota Tangerang.
- **`SUPER_ADMIN`**: Persetujuan akhir verifikasi/publikasi/papanisasi, manajemen pengguna, WA blast, audit penuh.
- **`CRON_SECRET`**: Header `Authorization: Bearer <CRON_SECRET>` atau `x-cron-secret` khusus worker antrean WAHA.

---

## 2. Auth & Keamanan Sesi (`/api/auth/*`)

> Kebijakan password aktif: **minimal 6 karakter, minimal 1 huruf besar (`A-Z`), minimal 1 angka (`0-9`), dan minimal 1 karakter spesial (`[^A-Za-z0-9]`)**.

| Method | Endpoint | Akses | Parameter / Body Utama | Deskripsi | Sumber |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `POST` | `/api/auth/register` | `PUBLIC` | JSON: `managerName`, `email`, `phone`, `username`, `password`, `worshipPlaceType`, `mosqueName`, `districtCode`, `subDistrictCode`, `fullAddress` | Registrasi pengurus + masjid baru secara atomik, kirim OTP email 6 digit, dan picu notifikasi. | `src/app/api/auth/register/route.ts` |
| `POST` | `/api/auth/verify-email` | `PUBLIC` | JSON: `email`, `otp` (6 digit) | Verifikasi email akun pengurus menggunakan kode OTP. | `src/app/api/auth/verify-email/route.ts` |
| `POST` | `/api/auth/login` | `PUBLIC` | JSON: `identifier` (username/email), `password` | Autentikasi akun (mendukung username maupun email, case-insensitive), rotasi `sessionVersion`, dan set cookie sesi `HttpOnly`. | `src/app/api/auth/login/route.ts` |
| `POST` | `/api/auth/logout` | Authenticated | — | Menghapus cookie sesi & mencatat audit log `AUTH_LOGOUT`. | `src/app/api/auth/logout/route.ts` |
| `GET` | `/api/auth/me` | Authenticated | — | Mengambil profil sesi actor aktif; otomatis membersihkan cookie jika sesi tidak valid/expired. | `src/app/api/auth/me/route.ts` |
| `POST` | `/api/auth/forgot-password` | `PUBLIC` | JSON: `email` | Meminta kode OTP 6 digit reset password via email (anti-enumeration). | `src/app/api/auth/forgot-password/route.ts` |
| `POST` | `/api/auth/reset-password` | `PUBLIC` | JSON: `email`, `otp`, `newPassword`, `confirmPassword` | Mengatur ulang password dengan OTP valid & merotasi `sessionVersion`. | `src/app/api/auth/reset-password/route.ts` |
| `POST` | `/api/auth/change-password` | Authenticated | JSON: `currentPassword`, `newPassword`, `confirmPassword` | Mengganti password akun aktif & merotasi sesi. | `src/app/api/auth/change-password/route.ts` |
| `POST` | `/api/auth/dev-login` | Dev Only | JSON: `role` (`PENGURUS_MASJID` \| `ADMIN_LTMNU` \| `SUPER_ADMIN`) | Login cepat khusus mode `NODE_ENV=development` (nonaktif di production). | `src/app/api/auth/dev-login/route.ts` |

---

## 3. Profil Akun & Avatar Cloudflare R2 (`/api/profile/*`)

| Method | Endpoint | Akses | Parameter / Body Utama | Deskripsi | Sumber |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `GET` | `/api/profile/me` | Authenticated | — | Mengambil detail profil akun pengguna yang sedang login. | `src/app/api/profile/me/route.ts` |
| `PATCH` | `/api/profile/me` | Authenticated | JSON: `name`, `email`, `phone` | Memperbarui data profil pribadi pengguna aktif. | `src/app/api/profile/me/route.ts` |
| `GET` | `/api/profile/me/avatar` | Authenticated | Query opsional: `v` (cache-buster) | Streaming gambar avatar pribadi dari Cloudflare R2 / Local Storage. | `src/app/api/profile/me/avatar/route.ts` |
| `POST` | `/api/profile/me/avatar` | Authenticated | `multipart/form-data`: `file` (JPG/PNG/WEBP) | Mengunggah/mengganti avatar pengguna ke Cloudflare R2 & memperbarui DB. | `src/app/api/profile/me/avatar/route.ts` |
| `DELETE` | `/api/profile/me/avatar` | Authenticated | — | Menghapus avatar pengguna aktif dari storage dan database. | `src/app/api/profile/me/avatar/route.ts` |

---

## 4. Portal Publik & Master Wilayah (`/api/public/*`, `/api/regions`)

| Method | Endpoint | Akses | Parameter / Query | Deskripsi | Sumber |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `GET` | `/api/public/dashboard` | `PUBLIC` | — | Statistik agregat publik masjid/musholla terverifikasi & terpublikasi (tanpa PII). | `src/app/api/public/dashboard/route.ts` |
| `GET` | `/api/public/directory` | `PUBLIC` | Query: `search`, `districtCode`, `type`, `format=csv` (opsional) | Direktori publik masjid/musholla terpublikasi (JSON atau ekspor CSV publik). | `src/app/api/public/directory/route.ts` |
| `GET` | `/api/public/mosques/[code]` | `PUBLIC` | Path: `code` (`ltmnuCode`) | Detail profil publik masjid/musholla berdasarkan kode registrasi LTMNU (untuk halaman QR). | `src/app/api/public/mosques/[code]/route.ts` |
| `GET` | `/api/public/documents/[id]` | `PUBLIC` | Path: `id` (UUID dokumen publik) | Streaming foto/dokumen publik (`isPublic=true`) dari masjid yang sudah terpublikasi. | `src/app/api/public/documents/[id]/route.ts` |
| `GET` | `/api/regions` | `PUBLIC` | — | Daftar master 13 kecamatan dan 104 kelurahan di Kota Tangerang. | `src/app/api/regions/route.ts` |

---

## 5. Dashboard Statistik (`/api/dashboard/*`, `/api/mosques/dashboard`)

| Method | Endpoint | Akses | Deskripsi | Sumber |
| :--- | :--- | :--- | :--- | :--- |
| `GET` | `/api/dashboard/admin` | `ADMIN_LTMNU`, `SUPER_ADMIN` | Statistik operasional & analitik dashboard admin (status pendataan, verifikasi, publikasi, pertumbuhan). | `src/app/api/dashboard/admin/route.ts` |
| `GET` | `/api/mosques/dashboard` | `PENGURUS_MASJID` | Ringkasan dashboard pengurus masjid (kelengkapan profil, jumlah takmir/fasilitas/kegiatan, tracking status, aktivitas terakhir). | `src/app/api/mosques/dashboard/route.ts` |

---

## 6. Manajemen Masjid, Dokumen & Alur Verifikasi (`/api/mosques/*`)

| Method | Endpoint | Akses | Parameter / Body Utama | Deskripsi | Sumber |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `GET` | `/api/mosques` | `ADMIN_LTMNU`, `SUPER_ADMIN` | Query: `search`, `districtCode`, `verificationStatus`, `publicationStatus` | Daftar seluruh masjid/musholla untuk admin beserta filter. | `src/app/api/mosques/route.ts` |
| `GET` | `/api/mosques/registrations` | `ADMIN_LTMNU`, `SUPER_ADMIN` | Query: `status`, `search` | Antrean verifikasi pendaftaran akun pengurus masjid baru. | `src/app/api/mosques/registrations/route.ts` |
| `POST` | `/api/mosques/registrations` | `ADMIN_LTMNU`, `SUPER_ADMIN` | JSON: `userId`, `decision` (`APPROVE` \| `REJECT`), `notes` | Menyetujui atau menolak pendaftaran akun pengurus masjid baru. | `src/app/api/mosques/registrations/route.ts` |
| `GET` | `/api/mosques/[id]` | Owner / Admin / Super Admin | Path: `id` (UUID masjid) | Mengambil profil lengkap masjid (termasuk ke-NU-an, karakteristik, dokumen, media sosial). | `src/app/api/mosques/[id]/route.ts` |
| `PATCH` | `/api/mosques/[id]/profile` | Owner / Admin / Super Admin | Path: `id` · JSON: `step` (1–5) + payload bagian profil | Menyimpan pembaruan profil masjid per bagian wizard & mencatat riwayat versi (`version`). | `src/app/api/mosques/[id]/profile/route.ts` |
| `POST` | `/api/mosques/[id]/documents` | Owner / Admin / Super Admin | `multipart/form-data`: `category`, `file`, `isPublic` | Mengunggah dokumen legalitas/SK/foto masjid ke R2/Local Storage (validasi magic bytes). | `src/app/api/mosques/[id]/documents/route.ts` |
| `GET` | `/api/mosques/[id]/history` | Owner / Admin / Super Admin | Path: `id` | Mengambil riwayat perubahan versi profil (`versionHistories`) & log verifikasi. | `src/app/api/mosques/[id]/history/route.ts` |
| `POST` | `/api/mosques/[id]/submit-verification` | `PENGURUS_MASJID` (owner) | Path: `id` | Mengajukan verifikasi profil masjid ke Admin LTMNU (**Fase 1 Notifikasi**). | `src/app/api/mosques/[id]/submit-verification/route.ts` |
| `POST` | `/api/mosques/[id]/review` | `ADMIN_LTMNU`, `SUPER_ADMIN` | Path: `id` · JSON: `notes` | Memulai pemeriksaan lapangan (`DALAM_PEMERIKSAAN`). | `src/app/api/mosques/[id]/review/route.ts` |
| `POST` | `/api/mosques/[id]/recommend` | `ADMIN_LTMNU` | Path: `id` · JSON: `decision` (`RECOMMEND` \| `REVISION`), `notes` | Admin LTMNU merekomendasikan ke Super Admin (**Fase 2 Eskalasi**) atau meminta revisi ke pengurus. | `src/app/api/mosques/[id]/recommend/route.ts` |
| `POST` | `/api/mosques/[id]/approve` | `SUPER_ADMIN` | Path: `id` · JSON: `decision` (`APPROVE` \| `REVISION` \| `REJECT`), `notes` | Keputusan akhir verifikasi (`TERVERIFIKASI` / `PERLU_REVISI` / `DITOLAK`) + **Fase 3 Notifikasi**. | `src/app/api/mosques/[id]/approve/route.ts` |
| `POST` | `/api/mosques/[id]/request-publication` | `PENGURUS_MASJID` / `ADMIN_LTMNU` | Path: `id` · JSON: `notes` | Mengajukan publikasi masjid terverifikasi ke Portal Publik. | `src/app/api/mosques/[id]/request-publication/route.ts` |
| `POST` | `/api/mosques/[id]/publication` | `SUPER_ADMIN` | Path: `id` · JSON: `decision` (`APPROVE` \| `REJECT`), `notes` | Keputusan publikasi masjid (`DISETUJUI` / `DITOLAK`) + upgrade tier kode LTMNU & **Fase 3 Notifikasi**. | `src/app/api/mosques/[id]/publication/route.ts` |

---

## 7. Pengurus / Takmir & Amanah NU (`/api/takmirs/*`)

| Method | Endpoint | Akses | Parameter / Body Utama | Deskripsi | Sumber |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `GET` | `/api/takmirs` | Owner / Admin / Super Admin | Query: `mosqueId` (opsional untuk admin) | Daftar pengurus/takmir masjid beserta jabatan & amanah NU. | `src/app/api/takmirs/route.ts` |
| `POST` | `/api/takmirs` | Owner / Admin / Super Admin | JSON: biodata takmir + `position` (`primaryRole`, `bidang`, `servicePeriod`, dll.) | Menambahkan data pengurus/takmir baru. | `src/app/api/takmirs/route.ts` |
| `PATCH` | `/api/takmirs/[id]` | Owner / Admin / Super Admin | Path: `id` · JSON: data takmir & jabatan | Memperbarui data pengurus/takmir. | `src/app/api/takmirs/[id]/route.ts` |
| `DELETE` | `/api/takmirs/[id]` | Owner / Admin / Super Admin | Path: `id` | Menghapus (soft delete) data takmir. | `src/app/api/takmirs/[id]/route.ts` |
| `POST` | `/api/takmirs/[id]/toggle-status` | Owner / Admin / Super Admin | Path: `id` · JSON: `isActive` | Mengaktifkan atau menonaktifkan status kepengurusan takmir. | `src/app/api/takmirs/[id]/toggle-status/route.ts` |
| `GET` | `/api/takmirs/nu-amanah` | Owner / Admin / Super Admin | Query: `takmirId` / `mosqueId` | Daftar riwayat amanah organisasi NU (Banom/Lembaga/Struktural) milik takmir. | `src/app/api/takmirs/nu-amanah/route.ts` |
| `POST` | `/api/takmirs/nu-amanah` | Owner / Admin / Super Admin | JSON: `takmirId`, `orgType`, `orgName`, `orgLevel`, `position`, `servicePeriod`, `notes` | Menambahkan catatan amanah organisasi NU pada takmir. | `src/app/api/takmirs/nu-amanah/route.ts` |
| `DELETE` | `/api/takmirs/nu-amanah/[id]` | Owner / Admin / Super Admin | Path: `id` | Menghapus catatan amanah NU tertentu. | `src/app/api/takmirs/nu-amanah/[id]/route.ts` |

---

## 8. Fasilitas Masjid (`/api/facilities/*`)

| Method | Endpoint | Akses | Parameter / Body Utama | Deskripsi | Sumber |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `GET` | `/api/facilities` | Owner / Admin / Super Admin | Query: `mosqueId` (opsional untuk admin) | Daftar inventaris fasilitas masjid. | `src/app/api/facilities/route.ts` |
| `POST` | `/api/facilities` | Owner / Admin / Super Admin | JSON: `category`, `name`, `unit`, `qty`, `condition`, `notes` | Menambahkan item fasilitas masjid baru. | `src/app/api/facilities/route.ts` |
| `POST` | `/api/facilities/initialize` | Owner / Admin / Super Admin | JSON: `mosqueId` (opsional) | Menginisialisasi 56 master fasilitas bawaan LTMNU untuk masjid terkait. | `src/app/api/facilities/initialize/route.ts` |
| `PATCH` | `/api/facilities/[id]` | Owner / Admin / Super Admin | Path: `id` · JSON: field fasilitas | Memperbarui data fasilitas masjid. | `src/app/api/facilities/[id]/route.ts` |
| `DELETE` | `/api/facilities/[id]` | Owner / Admin / Super Admin | Path: `id` | Menghapus (soft delete) item fasilitas. | `src/app/api/facilities/[id]/route.ts` |

---

## 9. Kegiatan & Asesmen 7 Bidang (`/api/activities`)

| Method | Endpoint | Akses | Parameter / Body Utama | Deskripsi | Sumber |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `GET` | `/api/activities` | Owner / Admin / Super Admin | Query: `mosqueId` (opsional untuk admin) | Mengambil jawaban & progres 7 bidang (29 indikator kegiatan masjid). | `src/app/api/activities/route.ts` |
| `PATCH` | `/api/activities` | Owner / Admin / Super Admin | JSON: `mosqueId`, `sectionCode` (`A`–`G`), `answers[]` | Menyimpan jawaban indikator kegiatan per bidang secara batch. | `src/app/api/activities/route.ts` |

---

## 10. Pengajuan Layanan Publikasi, QR-LTMNU & Papanisasi — Pengurus (`/api/branding-requests/*`)

| Method | Endpoint | Akses | Parameter / Body Utama | Deskripsi | Sumber |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `GET` | `/api/branding-requests` | Owner / Admin / Super Admin | Query: `mosqueId` (opsional) | Daftar riwayat permohonan layanan (Publikasi Portal / QR-LTMNU / Papanisasi). | `src/app/api/branding-requests/route.ts` |
| `POST` | `/api/branding-requests` | `PENGURUS_MASJID` (owner) | JSON: `mosqueId`, `type` (`PUBLIKASI_PORTAL` \| `QR_CODE_LTMNU` \| `PLANG_PAPANISASI`) | Mengajukan paket layanan (wajib masjid `TERVERIFIKASI`) + sinkron status & **Fase 1 Notifikasi**. | `src/app/api/branding-requests/route.ts` |
| `PATCH` | `/api/branding-requests/[id]` | `ADMIN_LTMNU`, `SUPER_ADMIN` | Path: `id` · JSON: `status` (`DIPROSES` \| `SELESAI` \| `DITOLAK`), `adminNotes` | Memproses / menyelesaikan permohonan + upgrade tier LTMNU otomatis & **Fase 2/3 Notifikasi**. | `src/app/api/branding-requests/[id]/route.ts` |

---

## 11. Pengajuan & Persetujuan Publikasi — Admin LTMNU → Super Admin (`/api/publications/*`)

| Method | Endpoint | Akses | Parameter / Body Utama | Deskripsi | Sumber |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `GET` | `/api/publications` | `ADMIN_LTMNU`, `SUPER_ADMIN` | Query: `page`, `limit`, `status`, `search` | Daftar paginasi pengajuan publikasi beserta bukti foto. | `src/app/api/publications/route.ts` |
| `POST` | `/api/publications` | `ADMIN_LTMNU` | `multipart/form-data`: `mosqueId`, `chronology`, `files[]` | Mengajukan permohonan publikasi masjid dengan bukti dokumentasi lapangan (**Fase 2 Eskalasi**). | `src/app/api/publications/route.ts` |
| `GET` | `/api/publications/[id]` | `ADMIN_LTMNU`, `SUPER_ADMIN` | Path: `id` | Detail lengkap pengajuan publikasi beserta daftar evidence. | `src/app/api/publications/[id]/route.ts` |
| `PATCH` | `/api/publications/[id]/review` | `SUPER_ADMIN` | Path: `id` · JSON: `decision` (`DISETUJUI` \| `REVISI` \| `DITOLAK`), `reviewNotes` | Keputusan Super Admin atas pengajuan publikasi + sinkron `Mosque.publicationStatus` & **Fase 3 Notifikasi**. | `src/app/api/publications/[id]/review/route.ts` |
| `GET` | `/api/publications/evidences/[id]` | `ADMIN_LTMNU`, `SUPER_ADMIN` | Path: `id` (UUID evidence) | Streaming private file bukti foto pengajuan publikasi dari R2/Local Storage. | `src/app/api/publications/evidences/[id]/route.ts` |

---

## 12. Pengajuan & Persetujuan Papanisasi / Plang (`/api/papanisasi/*`)

| Method | Endpoint | Akses | Parameter / Body Utama | Deskripsi | Sumber |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `GET` | `/api/papanisasi` | `ADMIN_LTMNU`, `SUPER_ADMIN` | Query: `page`, `limit`, `status`, `search` | Daftar paginasi pengajuan papanisasi masjid beserta foto posisi plang. | `src/app/api/papanisasi/route.ts` |
| `POST` | `/api/papanisasi` | `ADMIN_LTMNU` | `multipart/form-data`: `mosqueId`, `positionDescription`, `files[]` (JPG/PNG/WEBP) | Mengajukan papanisasi masjid dengan foto posisi penempatan plang ke R2 (**Fase 2 Eskalasi**). | `src/app/api/papanisasi/route.ts` |
| `GET` | `/api/papanisasi/[id]` | `ADMIN_LTMNU`, `SUPER_ADMIN` | Path: `id` | Detail pengajuan papanisasi beserta daftar foto posisi plang. | `src/app/api/papanisasi/[id]/route.ts` |
| `PATCH` | `/api/papanisasi/[id]/review` | `SUPER_ADMIN` | Path: `id` · JSON: `decision` (`DISETUJUI` \| `REVISI` \| `DITOLAK`), `reviewNotes` | Keputusan persetujuan papanisasi + upgrade kode LTMNU ke Tier `T3` & **Fase 3 Notifikasi**. | `src/app/api/papanisasi/[id]/review/route.ts` |

---

## 13. Streaming File Private RBAC (`/api/files/[documentId]`)

| Method | Endpoint | Akses | Parameter | Deskripsi | Sumber |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `GET` | `/api/files/[documentId]` | Authenticated (RBAC) | Path: `documentId` (UUID) | Streaming private dokumen masjid (`MosqueDocument`) atau foto posisi plang (`PapanisasiPhoto`) dari R2/Local Storage dengan proteksi kepemilikan/role. | `src/app/api/files/[documentId]/route.ts` |

---

## 14. Notifikasi Dual-Channel & Antrean WAHA (`/api/notifications/*`)

| Method | Endpoint | Akses | Parameter / Body Utama | Deskripsi | Sumber |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `GET` | `/api/notifications` | Authenticated (own) | Query: `page`, `limit`, `isRead`, `category`, `includeDeleted` | Daftar notifikasi milik user aktif + `unreadCount` untuk Notification Bell. | `src/app/api/notifications/route.ts` |
| `POST` | `/api/notifications` | `ADMIN_LTMNU`, `SUPER_ADMIN` | JSON: `userId`, `title`, `message`, `category`, `channel`, dll. | Membuat notifikasi manual (in-app / WhatsApp / dual-channel). | `src/app/api/notifications/route.ts` |
| `PATCH` | `/api/notifications` | Authenticated (own) | — | Menandai seluruh notifikasi milik user aktif sebagai sudah dibaca (`markAllAsRead`). | `src/app/api/notifications/route.ts` |
| `GET` | `/api/notifications/[id]` | Owner / Super Admin | Path: `id` | Mengambil detail 1 notifikasi. | `src/app/api/notifications/[id]/route.ts` |
| `PATCH` | `/api/notifications/[id]` | Owner / Super Admin | Path: `id` · JSON: `isRead` | Memperbarui status baca notifikasi. | `src/app/api/notifications/[id]/route.ts` |
| `DELETE` | `/api/notifications/[id]` | Owner / Super Admin | Path: `id` | Menghapus (soft delete) notifikasi. | `src/app/api/notifications/[id]/route.ts` |
| `PATCH` | `/api/notifications/[id]/read` | Owner | Path: `id` | Endpoint khusus menandai 1 notifikasi sebagai sudah dibaca (`isRead: true`). | `src/app/api/notifications/[id]/read/route.ts` |
| `POST` / `PATCH` | `/api/notifications/[id]/restore` | Owner / Super Admin | Path: `id` | Memulihkan notifikasi yang terhapus (soft-deleted). | `src/app/api/notifications/[id]/restore/route.ts` |
| `POST` | `/api/notifications/workflow-event` | Authenticated (sesuai fase) | JSON: `phase` (`PHASE_1_SUBMISSION` \| `PHASE_2_ESCALATION` \| `PHASE_3_DECISION`), `mosqueId`, `category`, `referenceId`, dll. | Memicu notifikasi dual-channel (DB Dashboard + Async WAHA Queue) untuk 3 fase alur kerja. | `src/app/api/notifications/workflow-event/route.ts` |
| `POST` | `/api/notifications/wa-blast` | `SUPER_ADMIN` | JSON: target filter & template status workflow | Mengirim siaran (WA blast) status workflow terjadwal melalui WAHA. | `src/app/api/notifications/wa-blast/route.ts` |
| `GET` | `/api/notifications/queue/process` | `SUPER_ADMIN` / `CRON_SECRET` | — | Melihat statistik antrean pengiriman WAHA (`PENDING`, `SENT`, `FAILED`, jatuh tempo retry). | `src/app/api/notifications/queue/process/route.ts` |
| `POST` | `/api/notifications/queue/process` | `SUPER_ADMIN` / `CRON_SECRET` | Query opsional: `batchSize` | Memproses / menguras antrean WAHA yang `PENDING` atau jatuh tempo retry exponential backoff. | `src/app/api/notifications/queue/process/route.ts` |

---

## 15. Laporan Resmi Terpadu per Role (`/api/reports/*`)

| Method | Endpoint | Akses | Query Parameter | Deskripsi | Sumber |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `GET` | `/api/reports/export` | `PENGURUS_MASJID`, `ADMIN_LTMNU`, `SUPER_ADMIN` | `format` (`excel` \| `csv` \| `json`), `districtCode`, `districtName`, `verificationStatus`, `mosqueType` *(filter wilayah otomatis dikunci ke masjid sendiri untuk `PENGURUS_MASJID`)* | Menghasilkan **satu dokumen laporan resmi terpadu berkop PCNU / LTMNU** (Excel Multi-Sheet `.xls`, CSV Terpadu `.csv`, atau JSON untuk cetak PDF resmi) sesuai hak akses role. | `src/app/api/reports/export/route.ts` |

---

## 16. Manajemen Pengguna / IAM (`/api/users/*`)

| Method | Endpoint | Akses | Parameter / Body Utama | Deskripsi | Sumber |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `GET` | `/api/users` | `SUPER_ADMIN` | Query: `search`, `role`, `status` | Daftar seluruh akun pengguna beserta statistik per role. | `src/app/api/users/route.ts` |
| `POST` | `/api/users` | `SUPER_ADMIN` | JSON: `name`, `email`, `username`, `phone`, `password`, `role`, `status`, `mosqueId` | Membuat akun pengguna baru (Admin LTMNU / Super Admin / Pengurus). | `src/app/api/users/route.ts` |
| `PATCH` | `/api/users/[id]` | `SUPER_ADMIN` | Path: `id` · JSON: `name`, `phone`, `password` (opsional), `role`, `status`, `mosqueId` | Memperbarui data, peran, status, atau password akun pengguna. | `src/app/api/users/[id]/route.ts` |
| `DELETE` | `/api/users/[id]` | `SUPER_ADMIN` | Path: `id` | Menghapus akun pengguna (dengan proteksi anti-self-delete). | `src/app/api/users/[id]/route.ts` |

---

## 17. Healthcheck & Observability (`/api/health`)

| Method | Endpoint | Akses | Parameter | Deskripsi | Sumber |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `GET` | `/api/health` | `PUBLIC` | — | Memeriksa status aplikasi & konektivitas database (`SELECT 1`) beserta latensi (`latencyMs`) dan `uptimeSeconds`. Mengembalikan HTTP `200` (`status: "ok"`) saat sehat atau HTTP `503` (`status: "degraded"`) saat DB gagal diakses. Digunakan oleh Docker/Traefik healthcheck. | `src/app/api/health/route.ts` |
