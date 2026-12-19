# Engineering Rules & Coding Standards (RULES.md)

Aturan teknis spesifik untuk pengembangan Backend Golang Microservices agar kode konsisten antara developer manusia dan AI Agent.

---

## 1. Daftar Library yang Diizinkan vs Dilarang

| Kategori | WAJIB / Diizinkan | DILARANG | Alasan |
| :--- | :--- | :--- | :--- |
| **PostgreSQL Driver** | `github.com/jackc/pgx/v5` + `sqlc` (opsional) | `gorm.io/gorm` | `pgx` memberi kontrol penuh atas transaksi RLS (`SET LOCAL`), performa tinggi, dan menghindari *magic query* ORM di sistem akuntansi. |
| **HTTP Router** | `github.com/go-chi/chi/v5` atau `net/http` Go 1.22+ | Framework berat dengan refleksi berlebih | Ringan, idiomatik, kompatibel penuh dengan `http.Handler`. |
| **Logging** | `log/slog` (Standard Library) | `fmt.Println`, `log.Printf`, `logrus` | Structured JSON logging native tanpa dependensi berat. |
| **UUID** | `github.com/google/uuid` (`uuid.NewV7()`) | `math/rand` | UUIDv7 ramah terhadap B-Tree index PostgreSQL. |
| **Validation** | `github.com/go-playground/validator/v10` | Validasi ad-hoc tersebar | Standarisasi validasi DTO di layer inbound. |
| **Money / Math** | `int64` (Rupiah), `github.com/shopspring/decimal` | `float32`, `float64` | Mencegah galat presisi pembulatan keuangan. |
| **Testing** | `testing`, `github.com/stretchr/testify`, `testcontainers-go` | Mock DB palsu untuk uji RLS | RLS wajib diuji langsung pada instance PostgreSQL asli via Testcontainers. |

---

## 2. Pola Error Handling
1. Definisikan domain error di `internal/domain/errors.go`:
   ```go
   var (
       ErrUnbalancedJournal   = errors.New("journal debit and credit must be balanced")
       ErrPeriodClosed        = errors.New("fiscal period is already closed")
       ErrInsufficientFund    = errors.New("insufficient restricted fund balance")
       ErrDuplicateIdempotency = errors.New("duplicate idempotency key")
   )
   ```
2. Layer `adapter/inbound/http` dan `grpc` bertugas memetakan domain error ke HTTP Status Code / gRPC Status Code yang sesuai (`ErrPeriodClosed` -> `422 Unprocessable Entity`, `ErrDuplicateIdempotency` -> `409 Conflict` atau return hasil sebelumnya).
3. Jangan pernah mengekspos raw SQL error atau stack trace ke response API publik.

---

## 3. Aturan Testing Wajib
- **Unit Test (`domain` & `application`):** Coverage minimal 80% untuk `ledger-service`. Wajib mencakup edge case: nominal negatif, jurnal tidak seimbang, saldo dana terikat tidak cukup, dan tanggal di periode tutup buku.
- **Integration Test (RLS & Outbox):** Setiap repository PostgreSQL wajib memiliki minimal 1 test yang memverifikasi bahwa query dari `Tenant A` tidak pernah bisa membaca atau memodifikasi data milik `Tenant B`.
