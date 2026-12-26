# =============================================================================
# TakmirAmanah (takmir-fund) Backend - Root Makefile
# =============================================================================

-include .env
export

COMPOSE_DEV  := docker compose --env-file .env -f deployments/docker-compose.dev.yml -p takmir-fund
COMPOSE_SVC  := docker compose --env-file .env -f deployments/docker-compose.services.yml -p takmir-fund
SERVICES     := api-gateway tenant-iam-service ledger-service donation-service reporting-service audit-notif-service
ALL_MODULES  := ./pkg/... $(foreach svc,$(SERVICES),./services/$(svc)/...) ./tests/security/...

.PHONY: help infra-up infra-down infra-reset init-db seed-demo \
        svc-up svc-build svc-down svc-ps svc-logs svc-clean \
        ts-up ts-status ts-logs \
        migrate-up migrate-down migrate-all-up \
        proto-gen test test-race test-integration vet lint tidy build-all docker-build-all

help:
	@echo "Target tersedia:"
	@echo "  make infra-up                    - Jalankan Redis, NATS, Jaeger, Prometheus"
	@echo "  make infra-down                  - Hentikan container infrastruktur lokal"
	@echo "  make infra-reset                 - Hentikan & hapus volume Redis/NATS lalu nyalakan ulang"
	@echo "  make svc-up                      - Jalankan seluruh stack (infrastruktur + 11 microservices + Tailscale)"
	@echo "  make svc-build                   - Build ulang & jalankan seluruh stack (--remove-orphans)"
	@echo "  make svc-down                    - Hentikan seluruh stack & bersihkan orphan container"
	@echo "  make svc-ps                      - Cek status & health seluruh container"
	@echo "  make svc-logs SERVICE=<name>     - Lihat log container (contoh: make svc-logs SERVICE=api-gateway)"
	@echo "  make svc-clean                   - Bersihkan container stopped & dangling Docker images"
	@echo "  make ts-up                       - Jalankan / recreate container Tailscale Auth & SSH"
	@echo "  make ts-status                   - Cek status koneksi Tailscale tailnet"
	@echo "  make ts-logs                     - Lihat log container Tailscale"
	@echo "  make init-db                     - Inisialisasi 5 DB, app_user (RLS), & pgbouncer.user_lookup di saas-postgres"
	@echo "  make seed-demo                   - Seed data demo idempotent (2 tenant, 4 peran, 4 jurnal, 1 kampanye QRIS)"
	@echo "  make migrate-up SERVICE=<name>   - Jalankan migrasi SQL UP untuk service tertentu (via Docker network)"
	@echo "  make migrate-down SERVICE=<name> - Rollback 1 langkah migrasi SQL untuk service tertentu (via Docker network)"
	@echo "  make migrate-all-up              - Jalankan migrasi SQL UP untuk seluruh service"
	@echo "  make proto-gen                   - Generate kode gRPC & Protobuf via buf"
	@echo "  make test                        - Jalankan seluruh unit test"
	@echo "  make test-race                   - Jalankan seluruh unit test dengan race detector"
	@echo "  make test-integration            - Jalankan integration test"
	@echo "  make vet                         - Jalankan go vet pada seluruh modul"
	@echo "  make lint                        - Jalankan golangci-lint pada seluruh modul"
	@echo "  make tidy                        - Jalankan go mod tidy + go work sync"
	@echo "  make build-all                   - Build seluruh binary service ke ./bin/"
	@echo "  make docker-build-all            - Build Docker image distroless untuk seluruh api & worker"

# -----------------------------------------------------------------------------
# Infrastruktur Lokal & Full Microservices Stack
# -----------------------------------------------------------------------------
infra-up:
	$(COMPOSE_DEV) up -d --wait

infra-down:
	$(COMPOSE_DEV) down --remove-orphans

infra-reset:
	$(COMPOSE_DEV) down -v --remove-orphans
	$(COMPOSE_DEV) up -d --wait

svc-up:
	$(COMPOSE_SVC) up -d --remove-orphans

svc-build:
	$(COMPOSE_SVC) up -d --build --remove-orphans

svc-down:
	$(COMPOSE_SVC) down --remove-orphans

svc-ps:
	$(COMPOSE_SVC) ps

svc-logs:
	$(COMPOSE_SVC) logs -f --tail=100 $(SERVICE)

svc-clean:
	docker container prune -f
	docker image prune -f

ts-up:
	$(COMPOSE_SVC) up -d --force-recreate takmir-fund-tailscale

ts-status:
	$(COMPOSE_SVC) exec takmir-fund-tailscale tailscale status

ts-logs:
	$(COMPOSE_SVC) logs -f --tail=100 takmir-fund-tailscale

init-db:
	docker exec -i saas-postgres psql -v ON_ERROR_STOP=1 -U $(or $(POSTGRES_ADMIN_USER),saas_admin) -d postgres < deployments/postgres/init-databases.sql

seed-demo:
	docker exec -i saas-postgres psql -v ON_ERROR_STOP=1 -U $(or $(POSTGRES_ADMIN_USER),saas_admin) -d postgres < deployments/postgres/seed-demo.sql

# -----------------------------------------------------------------------------
# Database Migrations (golang-migrate via saas-db-network)
# -----------------------------------------------------------------------------
migrate-up:
	@if [ -z "$(SERVICE)" ]; then echo "Error: tentukan SERVICE=<service-name> (contoh: make migrate-up SERVICE=ledger-service)"; exit 1; fi
	@case "$(SERVICE)" in \
		tenant-iam-service)  DB_URL="$(TENANT_IAM_MIGRATE_URL)" ;; \
		ledger-service)      DB_URL="$(LEDGER_MIGRATE_URL)" ;; \
		donation-service)    DB_URL="$(DONATION_MIGRATE_URL)" ;; \
		reporting-service)   DB_URL="$(REPORTING_MIGRATE_URL)" ;; \
		audit-notif-service) DB_URL="$(AUDIT_MIGRATE_URL)" ;; \
		*) echo "Unknown service: $(SERVICE)"; exit 1 ;; \
	esac; \
	docker run --rm --network saas-db-network -v "$(CURDIR)/services/$(SERVICE)/migrations:/migrations:ro" \
		migrate/migrate -path=/migrations -database "$$DB_URL" up

migrate-down:
	@if [ -z "$(SERVICE)" ]; then echo "Error: tentukan SERVICE=<service-name>"; exit 1; fi
	@case "$(SERVICE)" in \
		tenant-iam-service)  DB_URL="$(TENANT_IAM_MIGRATE_URL)" ;; \
		ledger-service)      DB_URL="$(LEDGER_MIGRATE_URL)" ;; \
		donation-service)    DB_URL="$(DONATION_MIGRATE_URL)" ;; \
		reporting-service)   DB_URL="$(REPORTING_MIGRATE_URL)" ;; \
		audit-notif-service) DB_URL="$(AUDIT_MIGRATE_URL)" ;; \
		*) echo "Unknown service: $(SERVICE)"; exit 1 ;; \
	esac; \
	docker run --rm --network saas-db-network -v "$(CURDIR)/services/$(SERVICE)/migrations:/migrations:ro" \
		migrate/migrate -path=/migrations -database "$$DB_URL" down 1

migrate-all-up:
	@for svc in $(SERVICES); do \
		if [ -d "services/$$svc/migrations" ]; then \
			echo "==> Migrating $$svc..."; \
			$(MAKE) migrate-up SERVICE=$$svc || exit 1; \
		fi; \
	done

# -----------------------------------------------------------------------------
# Protobuf / gRPC (buf)
# -----------------------------------------------------------------------------
proto-gen:
	@echo "==> Generating gRPC & Protobuf stubs via buf..."
	buf generate api/proto

# -----------------------------------------------------------------------------
# Testing, Linting & Quality
# -----------------------------------------------------------------------------
test:
	go test -v -cover $(ALL_MODULES)

test-race:
	CGO_ENABLED=1 go test -race -v $(ALL_MODULES)

test-integration:
	go test -tags=integration -v -cover $(ALL_MODULES)

vet:
	go vet $(ALL_MODULES)

lint:
	golangci-lint run $(ALL_MODULES)

tidy:
	cd pkg && go mod tidy
	@for svc in $(SERVICES); do \
		if [ -f "services/$$svc/go.mod" ]; then \
			echo "==> Tidying $$svc..."; \
			(cd "services/$$svc" && go mod tidy) || exit 1; \
		fi; \
	done
	go work sync

# -----------------------------------------------------------------------------
# Build
# -----------------------------------------------------------------------------
build-all:
	@mkdir -p bin
	@for svc in $(SERVICES); do \
		if [ -d "services/$$svc/cmd/api" ]; then \
			echo "==> Building $$svc-api..."; \
			go build -o "bin/$$svc-api" "./services/$$svc/cmd/api" || exit 1; \
		fi; \
		if [ -d "services/$$svc/cmd/worker" ]; then \
			echo "==> Building $$svc-worker..."; \
			go build -o "bin/$$svc-worker" "./services/$$svc/cmd/worker" || exit 1; \
		fi; \
	done

IMAGE_REPO ?= masjidfin
IMAGE_TAG  ?= latest

docker-build-all:
	@for svc in $(SERVICES); do \
		if [ -d "services/$$svc/cmd/api" ]; then \
			echo "==> Docker build $(IMAGE_REPO)/$$svc-api:$(IMAGE_TAG)..."; \
			DOCKER_BUILDKIT=1 docker build -f deployments/Dockerfile.service \
				--build-arg SERVICE=$$svc --build-arg CMD=api \
				-t "$(IMAGE_REPO)/$$svc-api:$(IMAGE_TAG)" . || exit 1; \
		fi; \
		if [ -d "services/$$svc/cmd/worker" ]; then \
			echo "==> Docker build $(IMAGE_REPO)/$$svc-worker:$(IMAGE_TAG)..."; \
			DOCKER_BUILDKIT=1 docker build -f deployments/Dockerfile.service \
				--build-arg SERVICE=$$svc --build-arg CMD=worker \
				-t "$(IMAGE_REPO)/$$svc-worker:$(IMAGE_TAG)" . || exit 1; \
		fi; \
	done