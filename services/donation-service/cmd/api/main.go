package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/masjidfin/backend/pkg/database"
	"github.com/masjidfin/backend/pkg/logger"
	"github.com/masjidfin/backend/pkg/middleware"
	"github.com/masjidfin/backend/pkg/telemetry"
	httpadapter "github.com/masjidfin/backend/services/donation-service/internal/adapter/inbound/http"
	grpcoutbound "github.com/masjidfin/backend/services/donation-service/internal/adapter/outbound/grpc"
	"github.com/masjidfin/backend/services/donation-service/internal/adapter/outbound/payment"
	"github.com/masjidfin/backend/services/donation-service/internal/adapter/outbound/postgres"
	"github.com/masjidfin/backend/services/donation-service/internal/application/usecase"
	"github.com/masjidfin/backend/services/donation-service/internal/config"
	"github.com/masjidfin/backend/services/donation-service/internal/domain/entity"
)

func main() {
	cfg := config.Load()
	log := logger.New(os.Stdout, logger.ParseLevel(cfg.LogLevel))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	shutdownTracer, err := telemetry.InitTracer(ctx, "donation-service", "1.0.0")
	if err != nil {
		log.Error("failed to initialize OpenTelemetry tracer", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer func() { _ = shutdownTracer(context.Background()) }()

	pool, err := database.NewPool(ctx, database.Config{DSN: cfg.DBURL})
	if err != nil {
		log.Error("failed to connect donation_db", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer pool.Close()

	tenantClient, err := grpcoutbound.NewTenantClient(cfg.TenantIAMGRPCAddr, cfg.TenantCacheTTL)
	if err != nil {
		log.Error("failed to dial tenant-iam-service", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer func() { _ = tenantClient.Close() }()

	providers := map[entity.PaymentProviderName]payment.Provider{
		entity.ProviderXendit:   payment.NewXenditProvider(cfg.XenditCallbackToken),
		entity.ProviderMidtrans: payment.NewMidtransProvider(cfg.MidtransServerKey),
	}
	defaultProvider := entity.ProviderXendit
	if cfg.AppEnv == "development" {
		providers[entity.ProviderMock] = payment.NewMockProvider(cfg.MockWebhookSecret)
		defaultProvider = entity.ProviderMock
	}

	repo := postgres.NewDonationRepository(database.NewTxManagerFromPool(pool))
	uc := usecase.NewDonationUseCase(repo, tenantClient, providers, defaultProvider)

	authMW, err := middleware.NewTakmirAuth(middleware.TakmirAuthConfig{
		BaseURL:           cfg.TakmirAuthAPIURL,
		CookieName:        cfg.SessionCookieName,
		Cache:             middleware.NewMemorySessionCache(),
		CacheTTL:          30 * time.Second,
		Logger:            log,
		DemoModeEnabled:   cfg.DemoModeEnabled,
		DemoSessionSecret: cfg.DemoSessionSecret,
	})
	if err != nil {
		log.Error("failed to initialize TakmirDigital auth middleware", slog.String("error", err.Error()))
		os.Exit(1)
	}

	httpServer := &http.Server{
		Addr: cfg.HTTPAddr,
		Handler: httpadapter.NewHandler(uc, log).Router(
			authMW.Middleware,
			telemetry.ReadinessCheck{Name: "postgres", Check: pool.Ping},
			telemetry.TCPReadinessCheck("nats", cfg.NATSURL),
		),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Info("donation-service HTTP listening", slog.String("addr", cfg.HTTPAddr))
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("HTTP server error", slog.String("error", err.Error()))
			stop()
		}
	}()

	<-ctx.Done()
	log.Info("shutting down donation-service")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutdownCtx)
}
