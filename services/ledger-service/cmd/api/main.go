package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"google.golang.org/grpc"

	"github.com/masjidfin/backend/pkg/database"
	"github.com/masjidfin/backend/pkg/logger"
	"github.com/masjidfin/backend/pkg/middleware"
	"github.com/masjidfin/backend/pkg/telemetry"
	grpcinbound "github.com/masjidfin/backend/services/ledger-service/internal/adapter/inbound/grpc"
	httpadapter "github.com/masjidfin/backend/services/ledger-service/internal/adapter/inbound/http"
	grpcoutbound "github.com/masjidfin/backend/services/ledger-service/internal/adapter/outbound/grpc"
	"github.com/masjidfin/backend/services/ledger-service/internal/adapter/outbound/postgres"
	"github.com/masjidfin/backend/services/ledger-service/internal/application/usecase"
	"github.com/masjidfin/backend/services/ledger-service/internal/config"
)

func main() {
	cfg := config.Load()
	log := logger.New(os.Stdout, logger.ParseLevel(cfg.LogLevel))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	shutdownTracer, err := telemetry.InitTracer(ctx, "ledger-service", "1.0.0")
	if err != nil {
		log.Error("failed to initialize OpenTelemetry tracer", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer func() { _ = shutdownTracer(context.Background()) }()

	pool, err := database.NewPool(ctx, database.Config{DSN: cfg.DBURL})
	if err != nil {
		log.Error("failed to connect ledger_db", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer pool.Close()

	tenantClient, err := grpcoutbound.NewTenantClient(cfg.TenantIAMGRPCAddr, cfg.ThresholdCacheTTL)
	if err != nil {
		log.Error("failed to dial tenant-iam-service", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer func() { _ = tenantClient.Close() }()

	repo := postgres.NewLedgerRepository(database.NewTxManagerFromPool(pool))
	uc := usecase.NewLedgerUseCase(repo, tenantClient)

	authMW, err := middleware.NewTakmirAuth(middleware.TakmirAuthConfig{
		BaseURL:           cfg.TakmirAuthAPIURL,
		CookieName:        cfg.SessionCookieName,
		Cache:             middleware.NewMemorySessionCache(),
		CacheTTL:          cfg.SessionCacheTTL,
		Logger:            log,
		DemoModeEnabled:   cfg.DemoModeEnabled,
		DemoSessionSecret: cfg.DemoSessionSecret,
	})
	if err != nil {
		log.Error("failed to initialize TakmirDigital auth middleware", slog.String("error", err.Error()))
		os.Exit(1)
	}

	httpHandler := httpadapter.NewHandler(uc, log)
	httpServer := &http.Server{
		Addr: cfg.HTTPAddr,
		Handler: httpHandler.Router(
			authMW.Middleware,
			telemetry.ReadinessCheck{Name: "postgres", Check: pool.Ping},
			telemetry.TCPReadinessCheck("nats", cfg.NATSURL),
		),
		ReadHeaderTimeout: 10 * time.Second,
	}

	grpcServer := grpc.NewServer(grpc.UnaryInterceptor(telemetry.GRPCUnaryServerInterceptor("ledger-service")))
	grpcinbound.RegisterLedgerServiceServer(grpcServer, grpcinbound.NewServer(uc))

	grpcLis, err := net.Listen("tcp", cfg.GRPCAddr)
	if err != nil {
		log.Error("failed to listen gRPC", slog.String("addr", cfg.GRPCAddr), slog.String("error", err.Error()))
		os.Exit(1)
	}

	go func() {
		log.Info("ledger-service HTTP listening", slog.String("addr", cfg.HTTPAddr))
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("HTTP server error", slog.String("error", err.Error()))
			stop()
		}
	}()

	go func() {
		log.Info("ledger-service gRPC listening", slog.String("addr", cfg.GRPCAddr))
		if err := grpcServer.Serve(grpcLis); err != nil {
			log.Error("gRPC server error", slog.String("error", err.Error()))
			stop()
		}
	}()

	<-ctx.Done()
	log.Info("shutting down ledger-service")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutdownCtx)
	grpcServer.GracefulStop()
}
