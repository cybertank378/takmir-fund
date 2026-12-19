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

	"github.com/masjidfin/backend/pkg/logger"
	"github.com/masjidfin/backend/pkg/middleware"
	"github.com/masjidfin/backend/pkg/telemetry"
	"github.com/masjidfin/backend/services/api-gateway/internal/config"
	"github.com/masjidfin/backend/services/api-gateway/internal/gateway"
)

func main() {
	cfg := config.Load()
	log := logger.New(os.Stdout, logger.ParseLevel(cfg.LogLevel))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	shutdownTracer, err := telemetry.InitTracer(ctx, "api-gateway", "1.0.0")
	if err != nil {
		log.Error("failed to initialize OpenTelemetry tracer", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer func() { _ = shutdownTracer(context.Background()) }()

	rl := gateway.NewRateLimiter(cfg.RedisAddr, cfg.RedisPassword)
	defer func() { _ = rl.Close() }()

	resolver, err := gateway.NewGRPCSlugResolver(cfg.TenantIAMGRPCAddr, 5*time.Minute)
	if err != nil {
		log.Error("failed to initialize gRPC slug resolver", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer func() { _ = resolver.Close() }()

	authMW, err := middleware.NewTakmirAuth(middleware.TakmirAuthConfig{
		BaseURL:           cfg.TakmirAuthAPIURL,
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

	dockerCtrl := gateway.NewDockerController(cfg.DockerSocketPath, cfg.DockerControlEnabled)

	router, err := gateway.NewRouter(gateway.Options{
		BaseDomain:         cfg.BaseDomain,
		CORSAllowedOrigins: cfg.CORSAllowedOrigins,
		Upstreams: gateway.Upstreams{
			TakmirAuthAPI: cfg.TakmirAuthAPIURL,
			TenantIAM:     cfg.TenantIAMHTTPURL,
			Ledger:        cfg.LedgerHTTPURL,
			Donation:      cfg.DonationHTTPURL,
			Reporting:     cfg.ReportingHTTPURL,
			AuditNotif:    cfg.AuditNotifHTTPURL,
		},
		RateLimiter:         rl,
		SlugResolver:        resolver,
		AuthMiddleware:      authMW.Middleware,
		ContainerController: dockerCtrl,
		ReadinessChecks: []telemetry.ReadinessCheck{
			telemetry.TCPReadinessCheck("redis", cfg.RedisAddr),
			telemetry.TCPReadinessCheck("tenant-iam-grpc", cfg.TenantIAMGRPCAddr),
		},
		Logger: log,
	})
	if err != nil {
		log.Error("failed to build gateway router", slog.String("error", err.Error()))
		os.Exit(1)
	}

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Info("api-gateway HTTP listening", slog.String("addr", cfg.HTTPAddr))
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("api-gateway server error", slog.String("error", err.Error()))
			stop()
		}
	}()

	<-ctx.Done()
	log.Info("shutting down api-gateway")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}
