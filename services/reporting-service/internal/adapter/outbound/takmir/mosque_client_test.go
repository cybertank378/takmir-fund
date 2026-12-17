package takmir_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/services/reporting-service/internal/adapter/outbound/takmir"
)

func TestMosqueClientFetchPublicAndCache(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path == "/api/public/mosques/al-ikhlas" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"mosque": map[string]any{
						"name":        "Masjid Al-Ikhlas Tangerang",
						"fullAddress": "Jl. Merdeka No. 10, Kota Tangerang",
						"latitude":    -6.178306,
						"longitude":   106.631889,
					},
				},
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	client := takmir.NewMosqueClient(srv.URL, 5*time.Minute)
	id := uuid.Must(uuid.NewV7())

	loc1 := client.GetMosqueLocation(context.Background(), id, "al-ikhlas")
	if loc1.CoordinateSource != "TAKMIR_DIGITAL_API" || loc1.Latitude != -6.178306 || loc1.Longitude != 106.631889 || loc1.Timezone != "Asia/Jakarta" {
		t.Fatalf("unexpected loc1: %+v", loc1)
	}
	if loc1.Name != "Masjid Al-Ikhlas Tangerang" {
		t.Fatalf("unexpected name: %q", loc1.Name)
	}

	// Second call must hit cache (still 1 HTTP request).
	_ = client.GetMosqueLocation(context.Background(), id, "al-ikhlas")
	if hits.Load() != 1 {
		t.Fatalf("expected 1 HTTP call (cached), got %d", hits.Load())
	}
}

func TestMosqueClientFallbackAndStringCoordinates(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/public/mosques/makassar-masjid" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name":      "Masjid Al-Markaz",
				"latitude":  "-5.147665",
				"longitude": "119.432731",
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	client := takmir.NewMosqueClient(srv.URL, time.Minute)
	locWita := client.GetMosqueLocation(context.Background(), uuid.New(), "makassar-masjid")
	if locWita.CoordinateSource != "TAKMIR_DIGITAL_API" || locWita.Timezone != "Asia/Makassar" {
		t.Fatalf("unexpected WITA loc: %+v", locWita)
	}

	// Unknown mosque falls back cleanly to default Tangerang coordinates.
	fb := client.GetMosqueLocation(context.Background(), uuid.New(), "tidak-ada")
	if fb.CoordinateSource != "DEFAULT_FALLBACK" || fb.Latitude != takmir.DefaultLatitude {
		t.Fatalf("expected fallback, got %+v", fb)
	}
}
