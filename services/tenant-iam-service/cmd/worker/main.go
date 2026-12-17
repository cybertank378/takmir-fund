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
	"github.com/masjidfin/backend/services/tenant-iam-service/internal/config"
)

func main() {
	cfg := config.Load()
	log := logger.New(os.Stdout, logger.ParseLevel(cfg.LogLevel))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Outbox worker polls cross-tenant unpublished events in outbox_events,
	// so it uses the system DSN (WorkerDBURL) rather than tenant-scoped app_user.
	pool, err := database.NewPool(ctx, database.Config{DSN: cfg.WorkerDBURL, MaxConns: 5, MinConns: 1})
	if err != nil {
		log.Error("failed to connect tenant_iam_db for outbox worker", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer pool.Close()

	natsClient, err := messaging.Connect(ctx, messaging.Config{
		URL:  cfg.NATSURL,
		Name: "tenant-iam-outbox-worker",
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

	relay, err := messaging.NewOutboxRelay(pool, natsClient, messaging.OutboxRelayConfig{
		PollInterval: cfg.OutboxPollInterval,
		BatchSize:    50,
	}, log)
	if err != nil {
		log.Error("failed to create outbox relay", slog.String("error", err.Error()))
		os.Exit(1)
	}

	log.Info("tenant-iam-service outbox worker started")
	if err := relay.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		log.Error("outbox relay stopped with error", slog.String("error", err.Error()))
		os.Exit(1)
	}
}
