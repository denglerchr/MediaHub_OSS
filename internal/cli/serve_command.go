package cli

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"mediahub_oss/docs" // to get the version
	"mediahub_oss/internal/cli/config"
	"mediahub_oss/internal/cli/initconfig"
	"mediahub_oss/internal/httpserver"
	ah "mediahub_oss/internal/httpserver/audithandler"
	"mediahub_oss/internal/httpserver/auth"
	dbh "mediahub_oss/internal/httpserver/databasehandler"
	eh "mediahub_oss/internal/httpserver/entryhandler"
	ih "mediahub_oss/internal/httpserver/infohandler"
	shh "mediahub_oss/internal/httpserver/sharehandler"
	sh "mediahub_oss/internal/httpserver/synchandler"
	th "mediahub_oss/internal/httpserver/tokenhandler"
	uh "mediahub_oss/internal/httpserver/userhandler"
	wh "mediahub_oss/internal/httpserver/webhookhandler"
	"mediahub_oss/internal/repository"
	"mediahub_oss/internal/repository/migrations"
	"mediahub_oss/internal/storage"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	// Aliased imports for your sub-handlers

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

func NewServeCommand(globalOptions *GlobalOptions, frontendFS fs.FS) *cobra.Command {

	serveCmd := &cobra.Command{
		Use:   "serve",
		Short: "Start the server",
		RunE: func(cmd *cobra.Command, args []string) error {
			return serve(globalOptions, frontendFS)
		},
	}

	registerFlags(serveCmd)

	return serveCmd
}

func registerFlags(cmd *cobra.Command) {

	// Operational & Startup Flags
	cmd.Flags().String("init_config", "", "Path to a TOML config file for one-time initialization.")
	cmd.Flags().String("password", "", "Password for the 'admin' user.")
	cmd.Flags().Bool("reset_pw", false, "If true, reset admin password on startup.")

	// Server Settings
	cmd.Flags().String("server-host", "0.0.0.0", "The host address to bind to.")
	cmd.Flags().Int("server-port", 8080, "The HTTP port to bind to.")
	cmd.Flags().String("server-basepath", "/", "The base path for reverse proxy.")
	cmd.Flags().String("server-max-sync-upload", "4MB", "RAM threshold for uploads.")
	cmd.Flags().StringSlice("server-cors-origins", []string{}, "Allowed CORS origins.")
	cmd.Flags().String("server-processing-n-ffmpeg-async", "auto", "Limit for asynchronous processors.")
	cmd.Flags().String("server-processing-n-ffmpeg-total", "auto", "Limit for all conversion processors.")

	// Database Settings
	cmd.Flags().String("database-driver", "sqlite", "Database driver (sqlite or postgres).")
	cmd.Flags().String("database-source", "mediahub.db", "Path to DB file or connection string.")
	cmd.Flags().Int("database-max-open-conns", 25, "PostgreSQL max open connections.")
	cmd.Flags().Int("database-max-idle-conns", 25, "PostgreSQL max idle connections.")

	// Storage Settings
	cmd.Flags().String("storage-type", "local", "Storage backend type (local or s3).")
	cmd.Flags().String("storage-local-root", "storage_root", "Root directory for local storage.")
	cmd.Flags().String("storage-s3-endpoint", "", "S3 API endpoint.")
	cmd.Flags().String("storage-s3-region", "", "S3 region.")
	cmd.Flags().String("storage-s3-bucket", "", "S3 bucket name.")
	cmd.Flags().String("storage-s3-access-key", "", "S3 Access Key.")
	cmd.Flags().String("storage-s3-secret-key", "", "S3 Secret Key.")
	cmd.Flags().Bool("storage-s3-use-ssl", true, "Enable HTTPS for S3 connection.")

	// Logging Settings
	cmd.Flags().String("logging-level", "info", "Logging verbosity.")
	cmd.Flags().String("logging-audit-type", "stdio", "Where to store audit logs.")
	cmd.Flags().Bool("logging-audit-enabled", false, "Toggle audit logging.")
	cmd.Flags().String("logging-audit-retention", "31d", "How long to keep audit logs.")

	// Media Settings
	cmd.Flags().String("media-ffmpeg-path", "", "Path to FFmpeg executable.")
	cmd.Flags().String("media-ffprobe-path", "", "Path to FFprobe executable.")

	// Auth Settings
	cmd.Flags().String("auth-jwt-access-duration", "5min", "Validity of the JWT.")
	cmd.Flags().String("auth-jwt-refresh-duration", "24h", "Validity of the refresh token.")
	cmd.Flags().String("auth-jwt-secret", "", "Secret key for signing JWTs.")
	cmd.Flags().Bool("auth-oidc-enabled", false, "Toggle OIDC integration.")
	cmd.Flags().Bool("auth-oidc-disable-login-page", false, "Disable frontend login page and redirect directly to OIDC.")
	cmd.Flags().String("auth-oidc-default-user-rights", "_oidc_user", "Default rights for new OIDC users.")
	cmd.Flags().String("auth-oidc-issuer-url", "", "OIDC Issuer URL.")
	cmd.Flags().String("auth-oidc-client-id", "", "OIDC Client ID.")
	cmd.Flags().String("auth-oidc-client-secret", "", "OIDC Client Secret.")
	cmd.Flags().String("auth-oidc-redirect-url", "", "OIDC Redirect callback URL (must end in /auth/callback). Defaults to '<origin>/auth/callback' if omitted.")

	// Webhook Settings
	cmd.Flags().StringSlice("webhooks-allowed-hosts", []string{}, "Allowed target hosts, wildcard/glob patterns (including '*' to allow all), IPs, or CIDRs for outbound webhooks (empty disables globally).")
	cmd.Flags().String("webhooks-timeout", config.DefaultWebhookTimeoutStr, "HTTP request timeout per webhook delivery attempt.")
	cmd.Flags().Int("webhooks-max-concurrency", config.DefaultWebhookMaxConcurrency, "Maximum concurrent webhook worker goroutines.")
	cmd.Flags().Int("webhooks-queue-size", config.DefaultWebhookQueueSize, "Bounded capacity of the in-memory webhook event channel.")

	// Sync Settings
	cmd.Flags().StringSlice("sync-allowed-hosts", []string{}, "Allowed target hosts, wildcard/glob patterns (including '*' to allow all), IPs, or CIDRs for Edge -> Central sync (empty disables globally).")
	cmd.Flags().String("sync-instance-id", "", "Edge instance identifier used in outbound Idempotency-Key generation (defaults to hardware ID on SQLite).")
	cmd.Flags().String("sync-timeout", config.DefaultSyncTimeoutStr, "Dial, response-header, and streaming idle timeout per sync upload.")
	cmd.Flags().Int("sync-max-concurrency-per-target", config.DefaultSyncMaxConcurrencyPerTarget, "Maximum concurrent sync uploads per target rule.")
	cmd.Flags().String("sync-poll-interval", config.DefaultSyncPollIntervalStr, "Fallback poll interval for sync retries and pending rows.")

	flagToViperKey := map[string]string{
		"server-host":                      "server.host",
		"server-port":                      "server.port",
		"server-basepath":                  "server.basepath",
		"server-max-sync-upload":           "server.max_sync_upload_size",
		"server-cors-origins":              "server.cors_allowed_origins",
		"server-processing-n-ffmpeg-async": "server.processing.n_ffmpeg_async",
		"server-processing-n-ffmpeg-total": "server.processing.n_ffmpeg_total",
		"database-driver":                  "database.driver",
		"database-source":                  "database.source",
		"database-max-open-conns":          "database.max_open_conns",
		"database-max-idle-conns":          "database.max_idle_conns",
		"storage-type":                     "storage.type",
		"storage-local-root":               "storage.local.root",
		"storage-s3-endpoint":              "storage.s3.endpoint",
		"storage-s3-region":                "storage.s3.region",
		"storage-s3-bucket":                "storage.s3.bucket",
		"storage-s3-access-key":            "storage.s3.access_key",
		"storage-s3-secret-key":            "storage.s3.secret_key",
		"storage-s3-use-ssl":               "storage.s3.use_ssl",
		"logging-level":                    "logging.level",
		"logging-audit-type":               "logging.audit.type",
		"logging-audit-enabled":            "logging.audit.enabled",
		"logging-audit-retention":          "logging.audit.retention",
		"media-ffmpeg-path":                "media.ffmpeg_path",
		"media-ffprobe-path":               "media.ffprobe_path",
		"auth-jwt-access-duration":         "auth.jwt.access_duration",
		"auth-jwt-refresh-duration":        "auth.jwt.refresh_duration",
		"auth-jwt-secret":                  "auth.jwt.secret",
		"auth-oidc-enabled":                "auth.oidc.enabled",
		"auth-oidc-disable-login-page":     "auth.oidc.disable_login_page",
		"auth-oidc-default-user-rights":    "auth.oidc.default_user_rights",
		"auth-oidc-issuer-url":             "auth.oidc.issuer_url",
		"auth-oidc-client-id":              "auth.oidc.client_id",
		"auth-oidc-client-secret":          "auth.oidc.client_secret",
		"auth-oidc-redirect-url":           "auth.oidc.redirect_url",
		"webhooks-allowed-hosts":           "webhooks.allowed_hosts",
		"webhooks-timeout":                 "webhooks.timeout",
		"webhooks-max-concurrency":         "webhooks.max_concurrency",
		"webhooks-queue-size":              "webhooks.queue_size",
		"sync-allowed-hosts":               "sync.allowed_hosts",
		"sync-instance-id":                 "sync.instance_id",
		"sync-timeout":                     "sync.timeout",
		"sync-max-concurrency-per-target":  "sync.max_concurrency_per_target",
		"sync-poll-interval":               "sync.poll_interval",
		"init_config":                      "init_config",
		"password":                         "password",
		"reset_pw":                         "reset_pw",
	}

	for flagName, viperKey := range flagToViperKey {
		if f := cmd.Flags().Lookup(flagName); f != nil {
			_ = viper.BindPFlag(viperKey, f)
		}
	}
}

func serve(globalOptions *GlobalOptions, frontendFS fs.FS) error {
	// Capture the start time for the InfoHandler's uptime calculation.
	startTime := time.Now()

	cfg := globalOptions.Conf
	logger := globalOptions.Logger
	if err := config.EnsureJWTSecret(globalOptions.CfgFilePath, cfg, logger); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	logger.Info("Bootstrapping MediaHub server...")

	// 1. Initialize repository and database schema.
	repo, err := initDatabaseAndSchema(ctx, cfg.Database, logger)
	if err != nil {
		return err
	}
	// Because we return errors now, this defer will always execute safely.
	defer repo.Close()

	// 2. Initialize storage provider.
	storageProvider, err := initStorage(cfg.Storage)
	if err != nil {
		return fmt.Errorf("failed to initialize storage provider: %w", err)
	}

	// 3. Process one-time initialization config if present.
	if err := processInitConfig(ctx, repo, logger); err != nil {
		logger.Warn("Initialization config processing failed", "error", err)
	}

	// 4. Initialize core background services.
	svcs, err := initServices(ctx, cfg, repo, storageProvider, logger)
	if err != nil {
		return err
	}
	// Cancel the context (stopping housekeeping scheduler and queue monitor)
	// before shutting down background services and closing the repository.
	defer func() {
		stop()
		svcs.closeServices()
	}()

	// 5. Build REST handlers.
	handlers, err := buildHandlers(cfg, repo, storageProvider, svcs, logger, startTime)
	if err != nil {
		return err
	}

	// 6. Setup router and start the HTTP server.
	return startServer(ctx, cfg, handlers, svcs.authMiddleware, frontendFS, logger)
}

// initDatabaseAndSchema initializes the repository connection, runs version check or auto-migration,
// and ensures the initial admin user is configured.
func initDatabaseAndSchema(ctx context.Context, dbCfg config.DatabaseConfig, logger *slog.Logger) (repository.Repository, error) {
	repo, err := initRepository(dbCfg)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize repository: %w", err)
	}

	// Verify or apply the database schema.
	if err := handleInitialMigration(ctx, repo, logger); err != nil {
		repo.Close()
		return nil, fmt.Errorf("failed to verify or apply database schema: %w", err)
	}

	// Ensure the admin user setup or password reset logic is performed.
	if err := EnsureAdminUser(ctx, repo, logger); err != nil {
		repo.Close()
		return nil, fmt.Errorf("admin user initialization failed: %w", err)
	}

	return repo, nil
}

// buildHandlers configures the Handler layer with dependency injection.
func buildHandlers(cfg *config.Config, repo repository.Repository, storageProvider storage.StorageProvider, svcs *backgroundServices, logger *slog.Logger, startTime time.Time) (*httpserver.Handlers, error) {
	serverCfg, err := cfg.GetServerConfig()
	if err != nil {
		return nil, fmt.Errorf("failed to parse server config: %w", err)
	}

	jwtCfg, err := cfg.GetJWTConfig()
	if err != nil {
		return nil, fmt.Errorf("failed to parse JWT config: %w", err)
	}

	oidcCfg := th.OIDCConfig{
		Enabled:           cfg.Auth.OIDC.Enabled,
		DefaultUserRights: cfg.Auth.OIDC.DefaultUserRights,
		IssuerURL:         cfg.Auth.OIDC.IssuerURL,
		ClientID:          cfg.Auth.OIDC.ClientID,
		ClientSecret:      cfg.Auth.OIDC.ClientSecret,
		RedirectURL:       cfg.Auth.OIDC.RedirectURL,
	}
	var oidcProvider th.OIDCProvider
	if oidcCfg.Enabled {
		ValidateOIDCRedirectURL(logger, oidcCfg.RedirectURL)
		oidcProvider = th.NewHTTPOIDCProvider(oidcCfg, logger)
	}

	infoH := ih.NewInfoHandler(
		docs.SwaggerInfo.Version,
		svcs.mediaConverter,
		ih.OIDCConfig{
			Enabled:           cfg.Auth.OIDC.Enabled,
			LoginPageDisabled: cfg.Auth.OIDC.DisableLoginPage,
			IssuerURL:         cfg.Auth.OIDC.IssuerURL,
			ClientID:          cfg.Auth.OIDC.ClientID,
			RedirectURL:       cfg.Auth.OIDC.RedirectURL,
		},
		oidcProvider,
		ih.FeaturesConfig{
			AuditLogs: cfg.Logging.Audit.Enabled && cfg.Logging.Audit.Type == "database",
			Webhooks:  svcs.webhookPolicy.IsEnabled(),
			Sync:      svcs.syncPolicy.IsEnabled(),
		},
	)
	infoH.StartTime = startTime

	var syncNotifier eh.SyncNotifier
	if svcs.syncWorker != nil {
		syncNotifier = svcs.syncWorker
	}

	return &httpserver.Handlers{
		InfoHandler: *infoH,
		EntryHandler: eh.EntryHandler{
			Logger:                 logger,
			Auditor:                svcs.auditLogger,
			Repo:                   repo,
			Storage:                storageProvider,
			MaxSyncUploadSizeBytes: int64(serverCfg.MaxSyncUploadSize),
			MediaConverter:         svcs.mediaConverter,
			Processor:              svcs.processor,
			Imports:                svcs.importManager,
			EventListener:          svcs.eventListener,
			SyncNotifier:           syncNotifier,
		},
		DatabaseHandler: dbh.DatabaseHandler{
			Logger:         logger,
			Auditor:        svcs.auditLogger,
			Repo:           repo,
			Storage:        storageProvider,
			HouseKeeper:    svcs.houseKeeper,
			MediaConverter: svcs.mediaConverter,
		},
		WebhookHandler: wh.WebhookHandler{
			Logger:     logger,
			Auditor:    svcs.auditLogger,
			Repo:       repo,
			HostPolicy: svcs.webhookPolicy,
			Dispatcher: svcs.webhookDispatcher,
		},
		SyncHandler: sh.SyncHandler{
			Logger:     logger,
			Auditor:    svcs.auditLogger,
			Repo:       repo,
			HostPolicy: svcs.syncPolicy,
			Worker:     svcs.syncWorker,
		},
		ShareHandler: shh.ShareHandler{
			Logger:  logger,
			Auditor: svcs.auditLogger,
			Repo:    repo,
		},
		UserHandler: uh.UserHandler{
			Logger:  logger,
			Auditor: svcs.auditLogger,
			Repo:    repo,
		},
		TokenHandler: th.TokenHandler{
			Logger:          logger,
			Auditor:         svcs.auditLogger,
			Repo:            repo,
			JWTSecret:       []byte(jwtCfg.Secret),
			AccessDuration:  jwtCfg.AccessDuration,
			RefreshDuration: jwtCfg.RefreshDuration,
			OIDCConfig:      oidcCfg,
			OIDCProvider:    oidcProvider,
		},
		AuditHandler: ah.AuditHandler{
			Logger: logger,
			Repo:   repo,
		},
	}, nil
}

// startServer configures the routing engine and binds the HTTP listener.
func startServer(ctx context.Context, cfg *config.Config, handlers *httpserver.Handlers, authMiddleware *auth.AuthMiddleware, frontendFS fs.FS, logger *slog.Logger) error {
	var fileSystem http.FileSystem
	if frontendFS != nil {
		// TODO: Update <base href> to the MEDIAHUB_SERVER_BASEPATH
		// or should we handle it later in SetupRouter?
		fileSystem = http.FS(frontendFS)
	}

	mux := httpserver.SetupRouter(handlers, fileSystem, authMiddleware, cfg.Server.Basepath, cfg.Server.CorsAllowedOrigins)

	addr := fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port)
	logger.Info("Starting HTTP server", "address", addr)

	server := &http.Server{
		Addr:    addr,
		Handler: mux,
	}

	serverErr := make(chan error, 1)
	go func() {
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			serverErr <- fmt.Errorf("server failed: %w", err)
		}
		close(serverErr)
	}()

	select {
	case err := <-serverErr:
		return err
	case <-ctx.Done():
		logger.Info("Shutting down HTTP server...")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			logger.Error("HTTP server shutdown error", "error", err)
		}
		return nil
	}
}

// handleInitialMigration checks the database version and only auto-migrates if it is a completely fresh installation (version 0).
// If the database exists, it verifies that the schema matches the required version.
func handleInitialMigration(ctx context.Context, repo repository.Repository, logger *slog.Logger) error {
	version, err := repo.GetMigrationVersion(ctx)
	if err != nil {
		return fmt.Errorf("could not determine database version: %w", err)
	}

	if version == 0 {
		logger.Info("Fresh database installation detected. Automatically applying initial schema...")
		if err := repo.MigrateUp(ctx); err != nil {
			return fmt.Errorf("initial migration failed: %w", err)
		}
		logger.Info("Initial database schema applied successfully.")
	} else {
		logger.Info("Existing database detected.", "version", repository.FormatVersion(version))
		if err := migrations.CheckVersion(version); err != nil {
			return err
		}
	}

	return nil
}

// processInitConfig checks for the init_config flag and applies the one-time configuration if present.
func processInitConfig(ctx context.Context, repo repository.Repository, logger *slog.Logger) error {
	initConfPath := viper.GetString("init_config")
	if initConfPath == "" {
		return nil // No init config provided, skip gracefully
	}

	logger.Info("Found init_config flag, attempting to apply initialization data", "path", initConfPath)
	initConfigData, err := initconfig.ParseInitConfig(initConfPath)
	if err != nil {
		return fmt.Errorf("failed to parse init config: %w", err)
	}

	// Apply the configuration to the database
	if err := initconfig.Apply(ctx, &initConfigData, repo, logger, initConfPath); err != nil {
		return fmt.Errorf("failed to apply init config: %w", err)
	}

	return nil
}

// ValidateOIDCRedirectURL checks if the configured OIDC redirect URL ends in /auth/callback and logs a warning if not.
func ValidateOIDCRedirectURL(logger *slog.Logger, redirectURL string) bool {
	if redirectURL != "" && !strings.HasSuffix(strings.TrimRight(redirectURL, "/"), "/auth/callback") {
		if logger != nil {
			logger.Warn("OIDC redirect URL does not end in '/auth/callback', which may cause SSO login or callback handling to fail", "redirect_url", redirectURL)
		}
		return false
	}
	return true
}
