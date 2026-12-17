package valueobject

import (
	"fmt"
	"strings"

	"github.com/masjidfin/backend/services/ledger-service/internal/domain"
)

// Money represents an exact Rupiah amount stored as int64 (NEVER float32/float64).
type Money int64

// NewMoney wraps an int64 Rupiah amount (allows zero or negative for balances).
func NewMoney(rupiah int64) Money {
	return Money(rupiah)
}

// NewPositiveMoney validates that rupiah > 0 before constructing Money.
func NewPositiveMoney(rupiah int64) (Money, error) {
	if rupiah <= 0 {
		return 0, domain.ErrInvalidAmount
	}
	return Money(rupiah), nil
}

func (m Money) Int64() int64     { return int64(m) }
func (m Money) IsZero() bool     { return m == 0 }
func (m Money) IsPositive() bool { return m > 0 }
func (m Money) Add(o Money) Money { return m + o }
func (m Money) Sub(o Money) Money { return m - o }

// String formats Money as "Rp 1.000.000" without floating-point arithmetic.
func (m Money) String() string {
	v := int64(m)
	neg := v < 0
	if neg {
		v = -v
	}
	s := fmt.Sprintf("%d", v)
	var parts []string
	for len(s) > 3 {
		parts = append([]string{s[len(s)-3:]}, parts...)
		s = s[:len(s)-3]
	}
	if s != "" {
		parts = append([]string{s}, parts...)
	}
	res := "Rp " + strings.Join(parts, ".")
	if neg {
		return "-" + res
	}
	return res
}
