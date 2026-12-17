package entity_test

import (
	"testing"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/services/donation-service/internal/domain/entity"
)

func TestDonationEntityHelpers(t *testing.T) {
	// NormalizeSlug
	if s, err := entity.NormalizeSlug("  Renovasi-Masjid-2026 "); err != nil || s != "renovasi-masjid-2026" {
		t.Fatalf("NormalizeSlug valid = (%q, %v)", s, err)
	}
	for _, bad := range []string{"", "ab", "bad slug!", "-leading"} {
		if _, err := entity.NormalizeSlug(bad); err == nil {
			t.Errorf("NormalizeSlug(%q) expected error", bad)
		}
	}

	// FormatExternalID & ParseExternalID
	tid := uuid.Must(uuid.NewV7())
	did := uuid.Must(uuid.NewV7())
	ext := entity.FormatExternalID(tid, did)
	gotT, gotD, err := entity.ParseExternalID(ext)
	if err != nil || gotT != tid || gotD != did {
		t.Fatalf("ParseExternalID(%q) = (%s, %s, %v)", ext, gotT, gotD, err)
	}
	for _, bad := range []string{
		"invalid",
		"bad:" + tid.String() + ":" + did.String(),
		"don:not-a-uuid:" + did.String(),
		"don:" + uuid.Nil.String() + ":" + did.String(),
		"don:" + tid.String() + ":not-a-uuid",
		"don:" + tid.String() + ":" + uuid.Nil.String(),
	} {
		if _, _, err := entity.ParseExternalID(bad); err == nil {
			t.Errorf("ParseExternalID(%q) expected error", bad)
		}
	}
}
