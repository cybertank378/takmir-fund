package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/masjidfin/backend/pkg/database"
	"github.com/masjidfin/backend/pkg/logger"
	"github.com/masjidfin/backend/pkg/messaging"
	"github.com/masjidfin/backend/services/reporting-service/internal/adapter/inbound/event"
	"github.com/masjidfin/backend/services/reporting-service/internal/adapter/inbound/worker"
	"github.com/masjidfin/backend/services/reporting-service/internal/adapter/outbound/cache"
	"github.com/masjidfin/backend/services/reporting-service/internal/adapter/outbound/postgres"
	"github.com/masjidfin/backend/services/reporting-service/internal/adapter/outbound/storage"
	"github.com/masjidfin/backend/services/reporting-service/internal/config"
)

func main() {
	cfg := config.Load()
	log := logger.New(os.Stdout, logger.ParseLevel(cfg.LogLevel))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := database.NewPool(ctx, database.Config{DSN: cfg.DBURL, MaxConns: 5, MinConns: 1})
	if err != nil {
		log.Error("failed to connect reporting_db", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer pool.Close()

	tvCache := cache.NewTVSummaryCache(cfg.RedisAddr, cfg.RedisPassword, cfg.TVCacheTTL)
	defer func() { _ = tvCache.Close() }()

	natsClient, err := messaging.Connect(ctx, messaging.Config{
		URL:  cfg.NATSURL,
		Name: "reporting-service-worker",
	}, log)
	if err != nil {
		log.Error("failed to connect NATS", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer natsClient.Close()

	if _, err := natsClient.EnsureDefaultStream(ctx); err != nil {
		log.Error("failed to ensure MASJIDFIN stream", slog.String("error", err.Error()))
		os.Exit(1)
	}

	repo := postgres.NewReportRepository(database.NewTxManagerFromPool(pool))
	consumer := event.NewJournalPostedConsumer(repo, tvCache, log)
	cc, err := consumer.Start(ctx, natsClient)
	if err != nil {
		log.Error("failed to start journal_posted consumer", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer cc.Stop()

	log.Info("reporting-service worker started (CQRS projector + async report job generator)")

	workerPool, err := database.NewPool(ctx, database.Config{DSN: cfg.WorkerDBURL, MaxConns: 5, MinConns: 1})
	if err != nil {
		log.Warn("async report job worker disabled (could not connect worker pool)", slog.String("error", err.Error()))
		<-ctx.Done()
		return
	}
	defer workerPool.Close()

	store := storage.NewLocalStorageAdapter(cfg.StorageDir, cfg.StoragePublicURL)
	jobWorker := worker.NewReportGeneratorWorker(
		worker.NewPGJobClaimer(workerPool),
		repo,
		store,
		2*time.Second,
		log,
	)
	_ = jobWorker.Run(ctx)
}
