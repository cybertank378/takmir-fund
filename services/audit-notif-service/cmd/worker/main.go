package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/masjidfin/backend/pkg/database"
	"github.com/masjidfin/backend/pkg/logger"
	"github.com/masjidfin/backend/pkg/messaging"
	"github.com/masjidfin/backend/services/audit-notif-service/internal/adapter/inbound/event"
	"github.com/masjidfin/backend/services/audit-notif-service/internal/adapter/outbound/notifier"
	"github.com/masjidfin/backend/services/audit-notif-service/internal/adapter/outbound/postgres"
	"github.com/masjidfin/backend/services/audit-notif-service/internal/adapter/outbound/waha"
	"github.com/masjidfin/backend/services/audit-notif-service/internal/application/port"
	"github.com/masjidfin/backend/services/audit-notif-service/internal/config"
)

func main() {
	cfg := config.Load()
	log := logger.New(os.Stdout, logger.ParseLevel(cfg.LogLevel))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := database.NewPool(ctx, database.Config{DSN: cfg.DBURL, MaxConns: 5, MinConns: 1})
	if err != nil {
		log.Error("failed to connect audit_db", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer pool.Close()

	var wahaClient *waha.Client
	if cfg.WAProvider == "self_hosted" && cfg.WAHABaseURL != "" {
		wahaClient, err = waha.NewClient(waha.Config{
			BaseURL: cfg.WAHABaseURL,
			APIKey:  cfg.WAHAAPIKey,
			Session: cfg.WAHASession,
			Logger:  log,
		})
		if err != nil {
			log.Error("failed to init WAHA client", slog.String("error", err.Error()))
			os.Exit(1)
		}
	}

	natsClient, err := messaging.Connect(ctx, messaging.Config{
		URL:  cfg.NATSURL,
		Name: "audit-notif-worker",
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

	repo := postgres.NewAuditRepository(database.NewTxManagerFromPool(pool))
	auditConsumer := event.NewDomainEventConsumer(repo, nil, "", log)
	ccAudit, err := auditConsumer.Start(ctx, natsClient)
	if err != nil {
		log.Error("failed to start audit consumer", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer ccAudit.Stop()

	var adapters []port.NotificationPort
	if wahaClient != nil {
		adapters = append(adapters, notifier.NewWAHAAdapter(wahaClient))
	}
	notifFactory := notifier.NewNotificationFactory(adapters...)
	donConsumer := event.NewDonationNotificationConsumer(repo, notifFactory, cfg.DefaultWAPhone, log)
	ccDon, err := donConsumer.Start(ctx, natsClient)
	if err != nil {
		log.Error("failed to start donation notification consumer", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer ccDon.Stop()

	log.Info("audit-notif-service worker started (audit consumer + donation notification consumer)")
	<-ctx.Done()
}
