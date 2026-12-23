package main

import (
	"context"

	libCommons "github.com/LerianStudio/lib-commons/v2/commons"
	libZap "github.com/LerianStudio/lib-commons/v2/commons/zap"
	httpIn "github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/in"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/http/out/midaz"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/postgres"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/adapters/providers/pluggy"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/bootstrap"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/domain"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/command"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/services/query"
	"github.com/LerianStudio/midaz-plugin-openfinance/internal/workers"
)

func main() {
	// 1. Initialize local .env if present
	libCommons.InitLocalEnvConfig()

	// 2. Load configuration from environment variables
	cfg := &bootstrap.Config{}
	if err := libCommons.SetConfigFromEnvVars(cfg); err != nil {
		panic(err)
	}

	// 3. Structured Logging (Zap)
	logger := libZap.InitializeLogger()

	// Fail fast on missing secrets (no insecure defaults)
	if err := cfg.Validate(); err != nil {
		logger.Fatalf("Invalid configuration: %v", err)
	}

	// 4. Initialize PostgreSQL Database, Run Migrations & Setup Repository
	var storageRepo domain.StorageRepository
	var heldStorage command.HeldStorage
	var overviewRepo domain.OverviewRepository
	db, err := postgres.ConnectPostgres(cfg.PostgreSQLDSN())
	if err != nil {
		logger.Warnf("PostgreSQL database connection deferred: %v", err)
	} else {
		if cfg.IsExternalDatabase() {
			logger.Infof("Connected to external PostgreSQL database via URL connection string")
		} else {
			logger.Infof("Connected to PostgreSQL database at %s:%s (database: %s)", cfg.DBHost, cfg.DBPort, cfg.DBName)
		}

		// Database Migration Governance: auto-migrate on startup if enabled
		if cfg.DBAutoMigrate {
			logger.Infof("Executing database migration governance check...")
			migrator := postgres.NewMigrator(db, logger)
			if err := migrator.MigrateUp(context.Background()); err != nil {
				logger.Fatalf("Database migration failed: %v", err)
			}
		} else {
			logger.Infof("Database auto-migration is disabled (DB_AUTO_MIGRATE=false)")
		}

		pgRepo := postgres.NewPostgresRepository(db)
		storageRepo = pgRepo
		heldStorage = pgRepo
		overviewRepo = pgRepo
	}

	// 5. Initialize Provider (openfinance direct or pluggy aggregator)
	provider, err := providers.NewProviderFactory(cfg)
	if err != nil {
		logger.Fatalf("Failed to initialize provider: %v", err)
	}
	logger.Infof("Initialized banking provider: %s", provider.GetName())

	// 6. Initialize Midaz API Client
	midazClient := midaz.NewMidazClient(cfg)

	// 7. External counterpart: always @external/BRL, auto-created by Midaz (never provisioned here).

	// 8. Initialize CQRS Application Services
	syncTransactionsCmd := command.NewSyncTransactionsUseCase(provider, midazClient, storageRepo)
	getSyncStatusQuery := query.NewGetSyncStatusUseCase(provider.GetName(), overviewRepo)
	overviewQuery := query.NewOverviewUseCase(overviewRepo, provider, logger)

	// 9. Setup Background Autonomous Sync Worker
	var syncWorker *workers.SyncWorker
	if storageRepo != nil {
		syncWorker = workers.NewSyncWorker(cfg, storageRepo, provider, midazClient, logger)
	}

	// 10. Setup Pluggy & Webhook Handlers
	var webhookHandler *httpIn.WebhookHandler
	var pluggyHandler *httpIn.PluggyHandler
	if cfg.PluggyEnabled() {
		pluggyClient, err := pluggy.NewPluggyClient(cfg)
		if err != nil {
			logger.Errorf("Pluggy client initialization failed; Pluggy endpoints are disabled: %v", err)
		} else {
			handlePluggyWebhookCmd := command.NewHandlePluggyWebhookUseCase(cfg, pluggyClient, storageRepo, midazClient, logger)
			createPluggyConnCmd := command.NewCreatePluggyConnectionUseCase(pluggyClient, midazClient, storageRepo, cfg)
			webhookHandler = httpIn.NewWebhookHandler(handlePluggyWebhookCmd, cfg.PluggyWebhookSecrets())
			pluggyHandler = httpIn.NewPluggyHandler(pluggyClient, createPluggyConnCmd)
			if syncWorker != nil {
				pluggyHandler.WithSyncNow(syncWorker.TriggerNow)
			}
			logger.Infof("Initialized Pluggy Connect & Webhook handlers")
		}
	}

	// 11. Setup HTTP In Adapters (Manifest + Sync + Webhooks + Pluggy + Internal + External + Health)
	manifestHandler := httpIn.NewManifestHandler(cfg)
	syncHandler := httpIn.NewSyncHandler(syncTransactionsCmd, getSyncStatusQuery).WithLogger(logger)
	var resolveHeldCmd *command.ResolveHeldTransactionUseCase
	if heldStorage != nil {
		resolveHeldCmd = command.NewResolveHeldTransactionUseCase(heldStorage, midazClient)
	}
	internalHandler := httpIn.NewInternalHandler(heldStorage, resolveHeldCmd)
	motherAccountHandler := httpIn.NewMotherAccountHandler(midazClient)
	router := httpIn.NewRouter(manifestHandler, syncHandler, webhookHandler, pluggyHandler, internalHandler, cfg.InternalAPIToken, cfg.GatewayAPIToken)
	motherAccountHandler.Register(router)
	httpIn.NewOverviewHandler(overviewQuery).Register(router)

	// 11. Start Service with graceful shutdown
	service := &bootstrap.Service{
		FiberApp: router,
		Config:   cfg,
		Logger:   logger,
		Worker:   syncWorker,
	}

	service.Run()
}
