package entity_test

import (
	"testing"

	"github.com/masjidfin/backend/services/tenant-iam-service/internal/domain/entity"
)

func TestParseLTMNUTier(t *testing.T) {
	cases := []struct {
		name               string
		code               string
		verificationStatus string
		publicationStatus  string
		want               string
	}{
		{"explicit T1 Masjid", "LTMNU-MA-T1 367101100100001", "BELUM_MENGISI", "BELUM_DIAJUKAN", "T1"},
		{"explicit T2 Masjid", "LTMNU-MA-T2 367101100100001", "TERVERIFIKASI", "DISETUJUI", "T2"},
		{"explicit T3 Musholla", "LTMNU-MU-T3 367101100200002", "TERVERIFIKASI", "DISETUJUI", "T3"},
		{"lowercase explicit", "ltmnu-mu-t2 367101100200002", "", "", "T2"},
		{"legacy code verified & approved -> T2", "TNG-001", "TERVERIFIKASI", "DISETUJUI", "T2"},
		{"legacy code pending -> T1", "TNG-002", "TERVERIFIKASI", "MENUNGGU_PERSETUJUAN", "T1"},
		{"empty code -> T1", "", "DRAFT", "BELUM_DIAJUKAN", "T1"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := entity.ParseLTMNUTier(tc.code, tc.verificationStatus, tc.publicationStatus); got != tc.want {
				t.Fatalf("ParseLTMNUTier(%q, %q, %q) = %q, want %q", tc.code, tc.verificationStatus, tc.publicationStatus, got, tc.want)
			}
		})
	}
}

func TestResolveMosqueQRMetadata(t *testing.T) {
	base := "https://takmirdigital.ltmnukotatangerang.com/"
	code := "LTMNU-MA-T2 367101100100001"

	// TERVERIFIKASI -> qr_eligible = true + properly URL-encoded profile path
	eligible, url := entity.ResolveMosqueQRMetadata(base, code, "TERVERIFIKASI")
	wantURL := "https://takmirdigital.ltmnukotatangerang.com/profil/LTMNU-MA-T2%20367101100100001"
	if !eligible || url != wantURL {
		t.Fatalf("TERVERIFIKASI = (%v, %q), want (true, %q)", eligible, url, wantURL)
	}

	// Non-verified statuses (DRAFT, DIAJUKAN, BELUM_MENGISI) -> qr_eligible = false & empty URL
	for _, st := range []string{"DRAFT", "DIAJUKAN", "BELUM_MENGISI", ""} {
		e, u := entity.ResolveMosqueQRMetadata(base, code, st)
		if e || u != "" {
			t.Fatalf("status %q = (%v, %q), want (false, \"\")", st, e, u)
		}
	}

	// Empty code even if TERVERIFIKASI -> qr_eligible = false
	if e, u := entity.ResolveMosqueQRMetadata(base, "   ", "TERVERIFIKASI"); e || u != "" {
		t.Fatalf("empty code = (%v, %q), want (false, \"\")", e, u)
	}
}
