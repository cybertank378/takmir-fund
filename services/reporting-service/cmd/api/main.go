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
	httpadapter "github.com/masjidfin/backend/services/reporting-service/internal/adapter/inbound/http"
	"github.com/masjidfin/backend/services/reporting-service/internal/adapter/outbound/cache"
	grpcoutbound "github.com/masjidfin/backend/services/reporting-service/internal/adapter/outbound/grpc"
	"github.com/masjidfin/backend/services/reporting-service/internal/adapter/outbound/kemenag"
	"github.com/masjidfin/backend/services/reporting-service/internal/adapter/outbound/postgres"
	"github.com/masjidfin/backend/services/reporting-service/internal/adapter/outbound/takmir"
	"github.com/masjidfin/backend/services/reporting-service/internal/config"
)

func main() {
	cfg := config.Load()
	log := logger.New(os.Stdout, logger.ParseLevel(cfg.LogLevel))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	shutdownTracer, err := telemetry.InitTracer(ctx, "reporting-service", "1.0.0")
	if err != nil {
		log.Error("failed to initialize OpenTelemetry tracer", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer func() { _ = shutdownTracer(context.Background()) }()

	pool, err := database.NewPool(ctx, database.Config{DSN: cfg.DBURL})
	if err != nil {
		log.Error("failed to connect reporting_db", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer pool.Close()

	tvCache := cache.NewTVSummaryCache(cfg.RedisAddr, cfg.RedisPassword, cfg.TVCacheTTL)
	defer func() { _ = tvCache.Close() }()

	tenantClient, err := grpcoutbound.NewTenantClient(cfg.TenantIAMGRPCAddr)
	if err != nil {
		log.Error("failed to dial tenant-iam-service", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer func() { _ = tenantClient.Close() }()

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
		log.Error("failed to init auth middleware", slog.String("error", err.Error()))
		os.Exit(1)
	}

	repo := postgres.NewReportRepository(database.NewTxManagerFromPool(pool))
	mosqueClient := takmir.NewMosqueClient(cfg.TakmirAuthAPIURL, 15*time.Minute)
	prayerClient := kemenag.NewPrayerClient(kemenag.Config{
		SIHATAPIURL:       cfg.KemenagSIHATAPIURL,
		SIHATAPIToken:     cfg.KemenagSIHATAPIToken,
		MyQuranAPIURL:     cfg.KemenagMyQuranAPIURL,
		DefaultWilayahBPS: cfg.KemenagDefaultWilayahBPS,
		DefaultCityID:     cfg.KemenagDefaultCityID,
		RedisAddr:         cfg.RedisAddr,
		RedisPassword:     cfg.RedisPassword,
		CacheTTL:          24 * time.Hour,
		HTTPTimeout:       3 * time.Second,
		Logger:            log,
	})
	defer func() { _ = prayerClient.Close() }()

	srv := &http.Server{
		Addr: cfg.HTTPAddr,
		Handler: httpadapter.NewHandler(repo, tvCache, tenantClient, log).
			WithMosqueClient(mosqueClient).
			WithPrayerClient(prayerClient).
			Router(
			authMW.Middleware,
			telemetry.ReadinessCheck{Name: "postgres", Check: pool.Ping},
			telemetry.TCPReadinessCheck("redis", cfg.RedisAddr),
			telemetry.TCPReadinessCheck("nats", cfg.NATSURL),
		),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Info("reporting-service HTTP listening", slog.String("addr", cfg.HTTPAddr))
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("HTTP server error", slog.String("error", err.Error()))
			stop()
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}
