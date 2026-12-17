//go:build integration

package postgres_test

import (
	"bytes"
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/masjidfin/backend/pkg/database"
	"github.com/masjidfin/backend/pkg/tenantctx"
	"github.com/masjidfin/backend/services/reporting-service/internal/adapter/outbound/cache"
	"github.com/masjidfin/backend/services/reporting-service/internal/adapter/outbound/exporter"
	"github.com/masjidfin/backend/services/reporting-service/internal/adapter/outbound/postgres"
	"github.com/masjidfin/backend/services/reporting-service/internal/domain/entity"
)

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func TestReportingCQRSIdempotencyRLSRedisAndExport(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	appDSN := envOrDefault("REPORTING_DB_URL", "postgresql://app_user:app_password@127.0.0.1:6432/reporting_db?sslmode=disable")
	adminDSN := envOrDefault("REPORTING_MIGRATE_URL", "postgresql://saas_admin:REPLACE_PASSWORD@127.0.0.1:6432/reporting_db?sslmode=disable")
	redisAddr := envOrDefault("REDIS_ADDR", "127.0.0.1:6379")

	appPool, err := database.NewPool(ctx, database.Config{DSN: appDSN, MaxConns: 4, MinConns: 1})
	if err != nil {
		t.Fatalf("connect app pool: %v", err)
	}
	defer appPool.Close()

	adminPool, err := database.NewPool(ctx, database.Config{DSN: adminDSN, MaxConns: 2, MinConns: 1})
	if err != nil {
		t.Fatalf("connect admin pool: %v", err)
	}
	defer adminPool.Close()

	tenantA := uuid.Must(uuid.NewV7())
	tenantB := uuid.Must(uuid.NewV7())

	t.Cleanup(func() {
		bg := context.Background()
		ids := []uuid.UUID{tenantA, tenantB}
		_, _ = adminPool.Exec(bg, "DELETE FROM report_jobs WHERE tenant_id = ANY($1)", ids)
		_, _ = adminPool.Exec(bg, "DELETE FROM journal_read_ledger WHERE tenant_id = ANY($1)", ids)
		_, _ = adminPool.Exec(bg, "DELETE FROM account_balances WHERE tenant_id = ANY($1)", ids)
		_, _ = adminPool.Exec(bg, "DELETE FROM fund_balances WHERE tenant_id = ANY($1)", ids)
		_, _ = adminPool.Exec(bg, "DELETE FROM processed_journal_events WHERE tenant_id = ANY($1)", ids)
	})

	repo := postgres.NewReportRepository(database.NewTxManagerFromPool(appPool))
	ctxA := tenantctx.WithTenantID(ctx, tenantA)
	ctxB := tenantctx.WithTenantID(ctx, tenantB)

	fundOPR := uuid.Must(uuid.NewV7())
	accCash := uuid.Must(uuid.NewV7())
	accRev := uuid.Must(uuid.NewV7())
	journalID := uuid.Must(uuid.NewV7())

	ev := entity.JournalPostedEvent{
		JournalEntryID:  journalID,
		TenantID:        tenantA,
		EntryNumber:     "INC-202612-TEST01",
		TransactionDate: "2026-12-16",
		Description:     "Infaq Kotak Jumat",
		SourceType:      "MANUAL",
		Lines: []entity.JournalPostedLine{
			{
				ID: uuid.Must(uuid.NewV7()), AccountID: accCash, AccountCode: "1101", AccountName: "Kas Tunai",
				AccountType: "ASSET", FundID: fundOPR, FundCode: "OPR", FundName: "Dana Operasional",
				RestrictionType: "UNRESTRICTED", Debit: 2_500_000, Credit: 0,
			},
			{
				ID: uuid.Must(uuid.NewV7()), AccountID: accRev, AccountCode: "4101", AccountName: "Penerimaan Infaq",
				AccountType: "REVENUE", FundID: fundOPR, FundCode: "OPR", FundName: "Dana Operasional",
				RestrictionType: "UNRESTRICTED", Debit: 0, Credit: 2_500_000,
			},
		},
	}

	// 1. Idempotent projection: 1st applies, 2nd skips.
	applied1, err := repo.ApplyJournalPosted(ctx, ev)
	if err != nil || !applied1 {
		t.Fatalf("ApplyJournalPosted #1 = (%v, %v), want (true, nil)", applied1, err)
	}
	applied2, err := repo.ApplyJournalPosted(ctx, ev)
	if err != nil || applied2 {
		t.Fatalf("ApplyJournalPosted #2 (duplicate) = (%v, %v), want (false, nil)", applied2, err)
	}

	// 2. Verify ISAK 35 Financial Position balances (Assets == Liabilities + NetAssets).
	pos, err := repo.GetFinancialPosition(ctxA)
	if err != nil {
		t.Fatalf("GetFinancialPosition: %v", err)
	}
	if pos.TotalAssets != 2_500_000 || pos.NetAssetsUnrestricted != 2_500_000 || pos.TotalAssets != pos.TotalLiabilities+pos.TotalNetAssets {
		t.Fatalf("unbalanced ISAK 35 position: %+v", pos)
	}

	// 3. Verify Weekly Friday report + Excel & PDF exporters.
	start := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	weekly, err := repo.GetWeeklyFridayReport(ctxA, start, end)
	if err != nil || weekly.TotalInflow != 2_500_000 || weekly.ClosingBalance != 2_500_000 {
		t.Fatalf("GetWeeklyFridayReport = (%+v, %v)", weekly, err)
	}

	xlsxBytes, err := exporter.ExportWeeklyExcel("Masjid Al-Ikhlas", weekly)
	if err != nil || !bytes.HasPrefix(xlsxBytes, []byte("PK")) {
		t.Fatalf("ExportWeeklyExcel invalid xlsx (len=%d, err=%v)", len(xlsxBytes), err)
	}
	pdfBytes, err := exporter.ExportWeeklyPDF("Masjid Al-Ikhlas", weekly)
	if err != nil || !bytes.HasPrefix(pdfBytes, []byte("%PDF")) {
		t.Fatalf("ExportWeeklyPDF invalid pdf (len=%d, err=%v)", len(pdfBytes), err)
	}

	// 4. Cross-tenant RLS isolation: Tenant B sees 0 fund balances.
	fundsB, err := repo.GetFundBalances(ctxB)
	if err != nil || len(fundsB) != 0 {
		t.Fatalf("Tenant B saw %d fund_balances (err=%v), want 0", len(fundsB), err)
	}

	// 5. Real Redis TVSummaryCache hit & invalidation.
	tvCache := cache.NewTVSummaryCache(redisAddr, "", 30*time.Second)
	defer func() { _ = tvCache.Close() }()

	tvCache.Set(ctx, tenantA, entity.TVSummary{Slug: "masjid-a", TotalBalance: 2_500_000})
	if cached, ok := tvCache.Get(ctx, tenantA); !ok || cached.TotalBalance != 2_500_000 {
		t.Fatalf("Redis cache miss/mismatch: (%+v, %v)", cached, ok)
	}
	tvCache.Invalidate(ctx, tenantA)
	if _, ok := tvCache.Get(ctx, tenantA); ok {
		t.Fatalf("expected Redis cache miss after Invalidate")
	}

	// 6. Async report_jobs lifecycle + cross-tenant RLS isolation.
	job, err := repo.CreateReportJob(ctxA, entity.ReportJob{
		TenantID:     tenantA,
		JobType:      "FINANCIAL_STATEMENT",
		OutputFormat: "PDF",
		RequestedBy:  uuid.Must(uuid.NewV7()),
		Parameters:   []byte(`{"start_date":"2026-12-01","end_date":"2026-12-31"}`),
	})
	if err != nil || job.Status != "PENDING" {
		t.Fatalf("CreateReportJob = (%+v, %v), want PENDING", job, err)
	}
	if err := repo.MarkJobProcessing(ctxA, job.ID); err != nil {
		t.Fatalf("MarkJobProcessing: %v", err)
	}
	if err := repo.MarkJobCompleted(ctxA, job.ID, "https://cdn.masjidfin.id/reports/dec-2026.pdf"); err != nil {
		t.Fatalf("MarkJobCompleted: %v", err)
	}
	doneJob, err := repo.GetReportJob(ctxA, job.ID)
	if err != nil || doneJob.Status != "COMPLETED" || doneJob.FileURL == nil {
		t.Fatalf("GetReportJob = (%+v, %v), want COMPLETED with file_url", doneJob, err)
	}
	// Tenant B MUST NOT see Tenant A's report job.
	if _, err := repo.GetReportJob(ctxB, job.ID); err != postgres.ErrReportJobNotFound {
		t.Fatalf("Tenant B GetReportJob = %v, want ErrReportJobNotFound", err)
	}
}
