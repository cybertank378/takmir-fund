package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/masjidfin/backend/pkg/tenantctx"
	"github.com/masjidfin/backend/services/reporting-service/internal/adapter/outbound/exporter"
	"github.com/masjidfin/backend/services/reporting-service/internal/adapter/outbound/storage"
	"github.com/masjidfin/backend/services/reporting-service/internal/domain/entity"
)

// ReportDataProvider abstracts read-model report queries and job status updates.
type ReportDataProvider interface {
	GetWeeklyFridayReport(ctx context.Context, startDate, endDate time.Time) (*entity.WeeklyFridayReport, error)
	MarkJobCompleted(ctx context.Context, jobID uuid.UUID, fileURL string) error
	MarkJobFailed(ctx context.Context, jobID uuid.UUID, errMsg string) error
}

// JobClaimer atomically claims PENDING report_jobs across tenants (`FOR UPDATE SKIP LOCKED`).
type JobClaimer interface {
	ClaimPendingJobs(ctx context.Context, limit int) ([]entity.ReportJob, error)
}

// PGJobClaimer implements JobClaimer using a PostgreSQL worker pool.
type PGJobClaimer struct {
	pool *pgxpool.Pool
}

func NewPGJobClaimer(pool *pgxpool.Pool) *PGJobClaimer {
	return &PGJobClaimer{pool: pool}
}

func (c *PGJobClaimer) ClaimPendingJobs(ctx context.Context, limit int) ([]entity.ReportJob, error) {
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin claim report_jobs tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	const sql = `
		WITH next_jobs AS (
			SELECT id
			FROM report_jobs
			WHERE status = 'PENDING'
			ORDER BY created_at ASC
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		)
		UPDATE report_jobs r
		SET status = 'PROCESSING', started_at = NOW()
		FROM next_jobs
		WHERE r.id = next_jobs.id
		RETURNING r.id, r.tenant_id, r.job_type, r.output_format, r.status,
		          r.requested_by, r.parameters, r.created_at
	`
	rows, err := tx.Query(ctx, sql, limit)
	if err != nil {
		return nil, fmt.Errorf("claim pending report_jobs: %w", err)
	}

	var jobs []entity.ReportJob
	for rows.Next() {
		var j entity.ReportJob
		if err := rows.Scan(
			&j.ID, &j.TenantID, &j.JobType, &j.OutputFormat, &j.Status,
			&j.RequestedBy, &j.Parameters, &j.CreatedAt,
		); err != nil {
			rows.Close()
			return nil, err
		}
		jobs = append(jobs, j)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit claim report_jobs tx: %w", err)
	}
	return jobs, nil
}

// ReportGeneratorWorker polls PENDING report_jobs, renders PDF/Excel files, uploads them via StorageAdapter,
// and updates report_jobs to COMPLETED or FAILED.
type ReportGeneratorWorker struct {
	claimer      JobClaimer
	dataProvider ReportDataProvider
	storage      storage.StorageAdapter
	log          *slog.Logger
	pollInterval time.Duration
	batchSize    int
}

func NewReportGeneratorWorker(
	claimer JobClaimer,
	dataProvider ReportDataProvider,
	store storage.StorageAdapter,
	pollInterval time.Duration,
	log *slog.Logger,
) *ReportGeneratorWorker {
	if pollInterval <= 0 {
		pollInterval = 2 * time.Second
	}
	if log == nil {
		log = slog.Default()
	}
	return &ReportGeneratorWorker{
		claimer:      claimer,
		dataProvider: dataProvider,
		storage:      store,
		log:          log,
		pollInterval: pollInterval,
		batchSize:    10,
	}
}

// Run polls and processes report jobs until ctx is cancelled.
func (w *ReportGeneratorWorker) Run(ctx context.Context) error {
	ticker := time.NewTicker(w.pollInterval)
	defer ticker.Stop()

	for {
		if err := w.PollOnce(ctx); err != nil && !errors.Is(err, context.Canceled) {
			w.log.Error("report worker poll error", slog.String("error", err.Error()))
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// PollOnce claims up to batchSize PENDING jobs and processes each one.
func (w *ReportGeneratorWorker) PollOnce(ctx context.Context) error {
	jobs, err := w.claimer.ClaimPendingJobs(ctx, w.batchSize)
	if err != nil {
		return err
	}
	for _, job := range jobs {
		w.ProcessJob(ctx, job)
	}
	return nil
}

// ProcessJob generates the requested PDF/XLSX file, uploads it via StorageAdapter,
// and marks the job COMPLETED or FAILED.
func (w *ReportGeneratorWorker) ProcessJob(ctx context.Context, job entity.ReportJob) {
	scopedCtx := tenantctx.WithTenantID(ctx, job.TenantID)

	startDate, endDate := parseJobDateRange(job.Parameters)
	rep, err := w.dataProvider.GetWeeklyFridayReport(scopedCtx, startDate, endDate)
	if err != nil {
		w.failJob(scopedCtx, job.ID, fmt.Sprintf("fetch report data: %v", err))
		return
	}

	var fileBytes []byte
	var contentType, ext string
	title := fmt.Sprintf("Laporan %s Masjid (ISAK 35)", job.JobType)

	switch strings.ToUpper(strings.TrimSpace(job.OutputFormat)) {
	case "XLSX", "EXCEL":
		fileBytes, err = exporter.ExportWeeklyExcel(title, rep)
		contentType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
		ext = "xlsx"
	default:
		fileBytes, err = exporter.ExportWeeklyPDF(title, rep)
		contentType = "application/pdf"
		ext = "pdf"
	}
	if err != nil {
		w.failJob(scopedCtx, job.ID, fmt.Sprintf("generate %s: %v", ext, err))
		return
	}

	filename := fmt.Sprintf("%s-%s.%s", strings.ToLower(job.JobType), job.ID.String()[:8], ext)
	fileURL, err := w.storage.Upload(scopedCtx, job.TenantID, filename, contentType, fileBytes)
	if err != nil {
		w.failJob(scopedCtx, job.ID, fmt.Sprintf("upload report file: %v", err))
		return
	}

	if err := w.dataProvider.MarkJobCompleted(scopedCtx, job.ID, fileURL); err != nil {
		w.log.Error("mark report job completed failed",
			slog.String("job_id", job.ID.String()),
			slog.String("error", err.Error()),
		)
		return
	}

	w.log.Info("async report job completed",
		slog.String("tenant_id", job.TenantID.String()),
		slog.String("job_id", job.ID.String()),
		slog.String("format", ext),
	)
}

func (w *ReportGeneratorWorker) failJob(ctx context.Context, jobID uuid.UUID, reason string) {
	w.log.Error("async report job failed",
		slog.String("job_id", jobID.String()),
		slog.String("error", reason),
	)
	_ = w.dataProvider.MarkJobFailed(ctx, jobID, reason)
}

func parseJobDateRange(raw json.RawMessage) (time.Time, time.Time) {
	end := time.Now().UTC()
	start := end.AddDate(0, 0, -30)
	var params struct {
		StartDate string `json:"start_date"`
		EndDate   string `json:"end_date"`
	}
	if err := json.Unmarshal(raw, &params); err == nil {
		if t, err := time.Parse("2006-01-02", params.StartDate); err == nil {
			start = t
		}
		if t, err := time.Parse("2006-01-02", params.EndDate); err == nil {
			end = t
		}
	}
	return start, end
}
