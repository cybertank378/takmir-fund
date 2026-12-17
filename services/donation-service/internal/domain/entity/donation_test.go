package entity_test

import (
	"testing"

	"github.com/masjidfin/backend/services/donation-service/internal/domain/entity"
)

func TestDonationStateMachine(t *testing.T) {
	tests := []struct {
		from entity.DonationStatus
		to   entity.DonationStatus
		want bool
	}{
		{entity.DonationPending, entity.DonationPaid, true},
		{entity.DonationPending, entity.DonationExpired, true},
		{entity.DonationPending, entity.DonationFailed, true},
		{entity.DonationPending, entity.DonationPending, false},
		{entity.DonationExpired, entity.DonationPaid, false},
		{entity.DonationFailed, entity.DonationPaid, false},
		{entity.DonationPaid, entity.DonationExpired, false},
		{entity.DonationPaid, entity.DonationFailed, false},
		{entity.DonationPaid, entity.DonationPaid, false},
	}

	for _, tc := range tests {
		if got := tc.from.CanTransitionTo(tc.to); got != tc.want {
			t.Errorf("%s.CanTransitionTo(%s) = %v, want %v", tc.from, tc.to, got, tc.want)
		}
	}
}
