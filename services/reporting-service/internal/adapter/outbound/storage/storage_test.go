package storage_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/services/reporting-service/internal/adapter/outbound/storage"
)

func TestLocalStorageAdapter(t *testing.T) {
	dir := t.TempDir()
	a := storage.NewLocalStorageAdapter(dir, "")
	tid := uuid.Must(uuid.NewV7())

	if _, err := a.Upload(context.Background(), uuid.Nil, "r.pdf", "application/pdf", []byte("x")); err == nil {
		t.Fatal("expected error for nil tenantID")
	}
	if _, err := a.Upload(context.Background(), tid, "   ", "application/pdf", []byte("x")); err == nil {
		t.Fatal("expected error for empty filename")
	}

	url, err := a.Upload(context.Background(), tid, "laporan.pdf", "application/pdf", []byte("pdf-bytes"))
	if err != nil {
		t.Fatalf("Upload failed: %v", err)
	}
	if !strings.HasPrefix(url, "http://localhost:2004/files/"+tid.String()+"/reports/laporan.pdf") {
		t.Fatalf("unexpected url = %q", url)
	}

	defaultDirAdapter := storage.NewLocalStorageAdapter("", "https://cdn.masjidfin.id/")
	if defaultDirAdapter == nil {
		t.Fatal("expected non-nil adapter")
	}
}

func TestS3StorageAdapter(t *testing.T) {
	if _, err := storage.NewS3StorageAdapter(storage.S3Config{}, nil); err == nil {
		t.Fatal("expected error when bucket is empty")
	}

	tid := uuid.Must(uuid.NewV7())
	unconfigured, err := storage.NewS3StorageAdapter(storage.S3Config{Bucket: "masjidfin"}, nil)
	if err != nil {
		t.Fatalf("NewS3StorageAdapter: %v", err)
	}
	if _, err := unconfigured.Upload(context.Background(), uuid.Nil, "a.xlsx", "application/octet-stream", nil); err == nil {
		t.Fatal("expected error for nil tenantID")
	}
	if _, err := unconfigured.Upload(context.Background(), tid, "a.xlsx", "application/octet-stream", nil); err == nil {
		t.Fatal("expected error when putBytes client is nil")
	}

	configured, err := storage.NewS3StorageAdapter(storage.S3Config{Bucket: "masjidfin"}, func(_ context.Context, key, _ string, _ []byte) (string, error) {
		return "https://s3.example.com/" + key, nil
	})
	if err != nil {
		t.Fatalf("NewS3StorageAdapter: %v", err)
	}
	url, err := configured.Upload(context.Background(), tid, "a.xlsx", "application/octet-stream", []byte("xlsx"))
	if err != nil || !strings.Contains(url, tid.String()+"/reports/a.xlsx") {
		t.Fatalf("S3 Upload = (%q, %v)", url, err)
	}
}
