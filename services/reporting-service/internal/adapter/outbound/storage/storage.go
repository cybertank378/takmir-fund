package storage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
)

// StorageAdapter abstracts object storage backends (Local Disk, S3, Cloudflare R2, GCS).
// Implementations MUST isolate objects under the tenant prefix `/{tenant_id}/reports/...`.
type StorageAdapter interface {
	Upload(ctx context.Context, tenantID uuid.UUID, filename, contentType string, data []byte) (string, error)
}

// LocalStorageAdapter stores generated report files on local disk (ideal for local dev & tests).
type LocalStorageAdapter struct {
	baseDir       string
	publicBaseURL string
}

// NewLocalStorageAdapter creates a local filesystem StorageAdapter.
func NewLocalStorageAdapter(baseDir, publicBaseURL string) *LocalStorageAdapter {
	if baseDir == "" {
		baseDir = "./storage"
	}
	publicBaseURL = strings.TrimRight(publicBaseURL, "/")
	if publicBaseURL == "" {
		publicBaseURL = "http://localhost:2004/files"
	}
	return &LocalStorageAdapter{
		baseDir:       baseDir,
		publicBaseURL: publicBaseURL,
	}
}

func (s *LocalStorageAdapter) Upload(_ context.Context, tenantID uuid.UUID, filename, _ string, data []byte) (string, error) {
	if tenantID == uuid.Nil {
		return "", errors.New("storage: tenant_id is required")
	}
	cleanName := filepath.Base(strings.TrimSpace(filename))
	if cleanName == "" || cleanName == "." || cleanName == ".." {
		return "", errors.New("storage: invalid filename")
	}

	dir := filepath.Join(s.baseDir, tenantID.String(), "reports")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", fmt.Errorf("storage: mkdir %s: %w", dir, err)
	}

	fullPath := filepath.Join(dir, cleanName)
	if err := os.WriteFile(fullPath, data, 0o600); err != nil {
		return "", fmt.Errorf("storage: write file: %w", err)
	}

	return fmt.Sprintf("%s/%s/reports/%s", s.publicBaseURL, tenantID.String(), cleanName), nil
}

// S3Config configures an S3/Cloudflare R2/MinIO compatible StorageAdapter.
type S3Config struct {
	Endpoint      string
	Bucket        string
	Region        string
	AccessKeyID   string
	SecretKey     string
	PublicBaseURL string
}

// S3StorageAdapter is an S3-compatible storage adapter skeleton for cloud deployments.
// Inject a concrete AWS SDK v2 PutObject/Presign client in production.
type S3StorageAdapter struct {
	cfg      S3Config
	putBytes func(ctx context.Context, key, contentType string, data []byte) (string, error)
}

func NewS3StorageAdapter(cfg S3Config, putFn func(ctx context.Context, key, contentType string, data []byte) (string, error)) (*S3StorageAdapter, error) {
	if cfg.Bucket == "" {
		return nil, errors.New("storage: S3 bucket is required")
	}
	return &S3StorageAdapter{cfg: cfg, putBytes: putFn}, nil
}

func (s *S3StorageAdapter) Upload(ctx context.Context, tenantID uuid.UUID, filename, contentType string, data []byte) (string, error) {
	if tenantID == uuid.Nil {
		return "", errors.New("storage: tenant_id is required")
	}
	cleanName := filepath.Base(strings.TrimSpace(filename))
	key := fmt.Sprintf("%s/reports/%s", tenantID.String(), cleanName)

	if s.putBytes != nil {
		return s.putBytes(ctx, key, contentType, data)
	}
	return "", errors.New("storage: S3 uploader client is not configured")
}
