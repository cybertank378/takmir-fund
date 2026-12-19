package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/masjidfin/backend/pkg/database"
	"github.com/masjidfin/backend/pkg/logger"
	"github.com/masjidfin/backend/pkg/messaging"
	"github.com/masjidfin/backend/services/ledger-service/internal/adapter/inbound/event"
	"github.com/masjidfin/backend/services/ledger-service/internal/adapter/outbound/postgres"
	"github.com/masjidfin/backend/services/ledger-service/internal/application/usecase"
	"github.com/masjidfin/backend/services/ledger-service/internal/config"
)

func main() {
	cfg := config.Load()
	log := logger.New(os.Stdout, logger.ParseLevel(cfg.LogLevel))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// App pool (RLS enforced) for tenant-scoped seeding consumer.
	appPool, err := database.NewPool(ctx, database.Config{DSN: cfg.DBURL, MaxConns: 5, MinConns: 1})
	if err != nil {
		log.Error("failed to connect ledger_db (app_user)", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer appPool.Close()

	// Worker pool (system DSN) for cross-tenant outbox_events relay.
	workerPool, err := database.NewPool(ctx, database.Config{DSN: cfg.WorkerDBURL, MaxConns: 5, MinConns: 1})
	if err != nil {
		log.Error("failed to connect ledger_db (worker)", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer workerPool.Close()

	natsClient, err := messaging.Connect(ctx, messaging.Config{
		URL:  cfg.NATSURL,
		Name: "ledger-service-worker",
	}, log)
	if err != nil {
		log.Error("failed to connect NATS JetStream", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer natsClient.Close()

	if _, err := natsClient.EnsureDefaultStream(ctx); err != nil {
		log.Error("failed to ensure MASJIDFIN stream", slog.String("error", err.Error()))
		os.Exit(1)
	}

	repo := postgres.NewLedgerRepository(database.NewTxManagerFromPool(appPool))
	uc := usecase.NewLedgerUseCase(repo, nil)

	consumer := event.NewTenantCreatedConsumer(uc, log).WithDemoMode(cfg.DemoModeEnabled)
	cc, err := consumer.Start(ctx, natsClient)
	if err != nil {
		log.Error("failed to start tenant.created consumer", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer cc.Stop()

	donationConsumer := event.NewDonationPaidConsumer(uc, log)
	ccDonation, err := donationConsumer.Start(ctx, natsClient)
	if err != nil {
		log.Error("failed to start donation.paid consumer", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer ccDonation.Stop()

	relay, err := messaging.NewOutboxRelay(workerPool, natsClient, messaging.OutboxRelayConfig{
		PollInterval: cfg.OutboxPollInterval,
		BatchSize:    50,
	}, log)
	if err != nil {
		log.Error("failed to create outbox relay", slog.String("error", err.Error()))
		os.Exit(1)
	}

	log.Info("ledger-service worker started (tenant.created consumer + outbox relay)")
	if err := relay.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		log.Error("outbox relay stopped with error", slog.String("error", err.Error()))
		os.Exit(1)
	}
}
