package valueobject_test

import (
	"errors"
	"testing"

	"github.com/masjidfin/backend/services/ledger-service/internal/domain"
	"github.com/masjidfin/backend/services/ledger-service/internal/domain/valueobject"
)

func TestMoney(t *testing.T) {
	if _, err := valueobject.NewPositiveMoney(0); !errors.Is(err, domain.ErrInvalidAmount) {
		t.Fatalf("expected ErrInvalidAmount for 0, got %v", err)
	}
	if _, err := valueobject.NewPositiveMoney(-500); !errors.Is(err, domain.ErrInvalidAmount) {
		t.Fatalf("expected ErrInvalidAmount for -500, got %v", err)
	}

	m1, err := valueobject.NewPositiveMoney(1_250_000)
	if err != nil || !m1.IsPositive() || m1.IsZero() || m1.Int64() != 1_250_000 {
		t.Fatalf("unexpected m1: %v, err=%v", m1, err)
	}
	if got := m1.String(); got != "Rp 1.250.000" {
		t.Fatalf("m1.String() = %q, want %q", got, "Rp 1.250.000")
	}

	m2 := valueobject.NewMoney(250_000)
	if sum := m1.Add(m2); sum.Int64() != 1_500_000 {
		t.Fatalf("Add() = %d, want 1500000", sum.Int64())
	}
	if diff := m2.Sub(m1); diff.String() != "-Rp 1.000.000" {
		t.Fatalf("Sub().String() = %q, want %q", diff.String(), "-Rp 1.000.000")
	}
	if !valueobject.NewMoney(0).IsZero() {
		t.Fatalf("expected NewMoney(0).IsZero() == true")
	}
}
