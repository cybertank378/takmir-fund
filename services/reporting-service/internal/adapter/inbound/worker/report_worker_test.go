package worker_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/services/reporting-service/internal/adapter/inbound/worker"
	"github.com/masjidfin/backend/services/reporting-service/internal/adapter/outbound/storage"
	"github.com/masjidfin/backend/services/reporting-service/internal/domain/entity"
)

type stubClaimer struct {
	jobs []entity.ReportJob
}

func (c *stubClaimer) ClaimPendingJobs(_ context.Context, _ int) ([]entity.ReportJob, error) {
	out := c.jobs
	c.jobs = nil
	return out, nil
}

type stubDataProvider struct {
	reportErr error
	completed map[uuid.UUID]string
	failed    map[uuid.UUID]string
}

func (p *stubDataProvider) GetWeeklyFridayReport(_ context.Context, start, end time.Time) (*entity.WeeklyFridayReport, error) {
	if p.reportErr != nil {
		return nil, p.reportErr
	}
	return &entity.WeeklyFridayReport{
		StartDate:      start.Format("2006-01-02"),
		EndDate:        end.Format("2006-01-02"),
		TotalInflow:    1_500_000,
		TotalOutflow:   500_000,
		NetChange:      1_000_000,
		ClosingBalance: 1_000_000,
		FundBalances: []entity.FundBalance{
			{FundCode: "OPR", FundName: "Dana Operasional", RestrictionType: "UNRESTRICTED", Balance: 1_000_000},
		},
	}, nil
}

func (p *stubDataProvider) MarkJobCompleted(_ context.Context, jobID uuid.UUID, fileURL string) error {
	if p.completed == nil {
		p.completed = make(map[uuid.UUID]string)
	}
	p.completed[jobID] = fileURL
	return nil
}

func (p *stubDataProvider) MarkJobFailed(_ context.Context, jobID uuid.UUID, errMsg string) error {
	if p.failed == nil {
		p.failed = make(map[uuid.UUID]string)
	}
	p.failed[jobID] = errMsg
	return nil
}

func TestReportGeneratorWorkerPDFXLSXAndFailure(t *testing.T) {
	tmpDir := t.TempDir()
	store := storage.NewLocalStorageAdapter(tmpDir, "https://cdn.masjidfin.id/files")

	tenantID := uuid.Must(uuid.NewV7())
	pdfJobID := uuid.Must(uuid.NewV7())
	xlsxJobID := uuid.Must(uuid.NewV7())

	claimer := &stubClaimer{
		jobs: []entity.ReportJob{
			{
				ID:           pdfJobID,
				TenantID:     tenantID,
				JobType:      "FINANCIAL_STATEMENT",
				OutputFormat: "PDF",
				Parameters:   []byte(`{"start_date":"2026-12-01","end_date":"2026-12-31"}`),
			},
			{
				ID:           xlsxJobID,
				TenantID:     tenantID,
				JobType:      "DONATION_SUMMARY",
				OutputFormat: "XLSX",
				Parameters:   []byte(`{"start_date":"2026-12-01","end_date":"2026-12-31"}`),
			},
		},
	}

	provider := &stubDataProvider{}
	w := worker.NewReportGeneratorWorker(claimer, provider, store, time.Second, slog.Default())

	if err := w.PollOnce(context.Background()); err != nil {
		t.Fatalf("PollOnce: %v", err)
	}

	// Verify PDF completed & file exists on disk with %PDF header.
	pdfURL, ok := provider.completed[pdfJobID]
	if !ok || !strings.HasSuffix(pdfURL, ".pdf") {
		t.Fatalf("expected completed PDF URL, got (%q, %v)", pdfURL, ok)
	}
	pdfFiles, _ := filepath.Glob(filepath.Join(tmpDir, tenantID.String(), "reports", "*.pdf"))
	if len(pdfFiles) != 1 {
		t.Fatalf("expected 1 PDF file on disk, got %d", len(pdfFiles))
	}
	pdfBytes, _ := os.ReadFile(pdfFiles[0])
	if !bytes.HasPrefix(pdfBytes, []byte("%PDF")) {
		t.Fatalf("generated PDF lacks %%PDF header")
	}

	// Verify XLSX completed & file exists on disk with PK (ZIP) header.
	xlsxURL, ok := provider.completed[xlsxJobID]
	if !ok || !strings.HasSuffix(xlsxURL, ".xlsx") {
		t.Fatalf("expected completed XLSX URL, got (%q, %v)", xlsxURL, ok)
	}
	xlsxFiles, _ := filepath.Glob(filepath.Join(tmpDir, tenantID.String(), "reports", "*.xlsx"))
	if len(xlsxFiles) != 1 {
		t.Fatalf("expected 1 XLSX file on disk, got %d", len(xlsxFiles))
	}
	xlsxBytes, _ := os.ReadFile(xlsxFiles[0])
	if !bytes.HasPrefix(xlsxBytes, []byte("PK")) {
		t.Fatalf("generated XLSX lacks PK header")
	}

	// Verify failure path marks job FAILED with error_message.
	failJobID := uuid.Must(uuid.NewV7())
	failProvider := &stubDataProvider{reportErr: errors.New("db timeout")}
	failWorker := worker.NewReportGeneratorWorker(&stubClaimer{
		jobs: []entity.ReportJob{{ID: failJobID, TenantID: tenantID, JobType: "WEEKLY_FRIDAY", OutputFormat: "PDF"}},
	}, failProvider, store, time.Second, slog.Default())

	if err := failWorker.PollOnce(context.Background()); err != nil {
		t.Fatalf("PollOnce fail case: %v", err)
	}
	if msg, ok := failProvider.failed[failJobID]; !ok || !strings.Contains(msg, "db timeout") {
		t.Fatalf("expected FAILED job with error_message containing 'db timeout', got (%q, %v)", msg, ok)
	}
}
