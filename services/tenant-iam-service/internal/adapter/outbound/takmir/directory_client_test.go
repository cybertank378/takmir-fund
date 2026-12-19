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

	"github.com/masjidfin/backend/services/tenant-iam-service/internal/adapter/outbound/takmir"
)

func TestHTTPDirectoryClientPaginationCachingAndDetail(t *testing.T) {
	id1 := uuid.Must(uuid.NewV7())
	id2 := uuid.Must(uuid.NewV7())
	var dirHits, detailHits atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/public/directory":
			dirHits.Add(1)
			page := r.URL.Query().Get("page")
			if page == "1" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true,
					"data": map[string]any{
						"items": []map[string]any{
							{
								"id":               id1.String(),
								"name":             "Masjid Al-Ikhlas",
								"ltmnuCode":        "LTMNU-TNG-001",
								"worshipPlaceType": "MASJID",
								"fullAddress":      "Jl. Merdeka No. 1",
								"districtName":     "Tangerang",
								"latitude":         -6.178306,
								"longitude":        106.631889,
							},
						},
						"pagination": map[string]any{
							"total":      2,
							"totalPages": 2,
						},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"items": []map[string]any{
						{
							"id":           id2.String(),
							"name":         "Musholla Al-Huda",
							"code":         "LTMNU-TNG-002",
							"type":         "MUSHOLLA",
							"address":      "Jl. Kisamaun No. 9",
							"district":     map[string]any{"name": "Karawaci"},
							"latitude":     "-6.185000",
							"longitude":    "106.615000",
						},
					},
					"pagination": map[string]any{
						"total":      2,
						"totalPages": 2,
					},
				},
			})
		case "/api/public/mosques/LTMNU-TNG-001":
			detailHits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"data": map[string]any{
					"mosque": map[string]any{
						"id":          id1.String(),
						"name":        "Masjid Al-Ikhlas",
						"ltmnuCode":   "LTMNU-TNG-001",
						"type":        "MASJID",
						"fullAddress": "Jl. Merdeka No. 1",
						"district":    "Tangerang",
						"latitude":    -6.178306,
						"longitude":   106.631889,
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := takmir.NewDirectoryClient(srv.URL, 5*time.Minute)

	// 1. Paginated fetch + cache hit
	p1, err := client.ListDirectory(context.Background(), 1, 1)
	if err != nil || len(p1.Items) != 1 || p1.Total != 2 || p1.TotalPages != 2 {
		t.Fatalf("ListDirectory page 1 = (%+v, %v)", p1, err)
	}
	if p1.Items[0].ID != id1 || p1.Items[0].Code != "LTMNU-TNG-001" || p1.Items[0].Latitude == nil {
		t.Fatalf("unexpected page 1 item: %+v", p1.Items[0])
	}
	// Repeat page 1 -> served from cache
	if _, err := client.ListDirectory(context.Background(), 1, 1); err != nil {
		t.Fatalf("cached ListDirectory failed: %v", err)
	}
	if dirHits.Load() != 1 {
		t.Fatalf("expected 1 HTTP call for cached page 1, got %d", dirHits.Load())
	}

	// 2. Detail lookup by code + cache hit
	det, err := client.GetMosqueByCode(context.Background(), "LTMNU-TNG-001")
	if err != nil || det.ID != id1 || det.Region != "Tangerang" {
		t.Fatalf("GetMosqueByCode = (%+v, %v)", det, err)
	}
	if _, err := client.GetMosqueByCode(context.Background(), "ltmnu-tng-001"); err != nil {
		t.Fatalf("cached GetMosqueByCode failed: %v", err)
	}
	if detailHits.Load() != 1 {
		t.Fatalf("expected 1 HTTP call for cached mosque detail, got %d", detailHits.Load())
	}

	// 3. ListAllDirectory (page 1 returns 1 item < 50, stops cleanly)
	all, err := client.ListAllDirectory(context.Background())
	if err != nil || len(all) != 1 {
		t.Fatalf("ListAllDirectory = (%d items, %v)", len(all), err)
	}
}
