package waha_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/masjidfin/backend/pkg/logger"
	"github.com/masjidfin/backend/services/audit-notif-service/internal/adapter/outbound/waha"
)

func TestWAHAClientSendTextAndPIIMasking(t *testing.T) {
	var gotAPIKey string
	var gotPayload map[string]string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/sendText" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		gotAPIKey = r.Header.Get("X-Api-Key")
		_ = json.NewDecoder(r.Body).Decode(&gotPayload)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"msg-1"}`))
	}))
	defer srv.Close()

	var logBuf bytes.Buffer
	client, err := waha.NewClient(waha.Config{
		BaseURL: srv.URL,
		APIKey:  "test-secret-key",
		Session: "default",
		Logger:  logger.New(&logBuf, slog.LevelInfo),
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	rawPhone := "081234567890"
	if err := client.SendText(context.Background(), rawPhone, "Alhamdulillah, donasi Rp 500.000 telah diterima."); err != nil {
		t.Fatalf("SendText: %v", err)
	}

	if gotAPIKey != "test-secret-key" {
		t.Fatalf("X-Api-Key = %q, want test-secret-key", gotAPIKey)
	}
	if gotPayload["session"] != "default" || gotPayload["chatId"] != "6281234567890@c.us" {
		t.Fatalf("unexpected WAHA payload: %+v", gotPayload)
	}
	if strings.Contains(logBuf.String(), rawPhone) || strings.Contains(logBuf.String(), "6281234567890") {
		t.Fatalf("PII leak detected in logs: %s", logBuf.String())
	}
}
