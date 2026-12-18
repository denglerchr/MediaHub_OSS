package cli

import (
	"context"
	"fmt"
	"log/slog"
	"mediahub_oss/docs"
	"mediahub_oss/internal/cli/config"
	"mediahub_oss/internal/housekeeping"
	"mediahub_oss/internal/httpserver/auth"
	eh "mediahub_oss/internal/httpserver/entryhandler"
	"mediahub_oss/internal/logging/audit"
	"mediahub_oss/internal/media/ffmpeg"
	"mediahub_oss/internal/processing"
	"mediahub_oss/internal/repository"
	"mediahub_oss/internal/shared"
	"mediahub_oss/internal/shared/outbound"
	"mediahub_oss/internal/storage"
	"mediahub_oss/internal/syncer"
	"mediahub_oss/internal/webhooks"
	"sync"
	"time"
)

// backgroundServices holds the initialized instances of all running background components.
type backgroundServices struct {
	logger            *slog.Logger
	houseKeeper       *housekeeping.HouseKeeper
	mediaConverter    *ffmpeg.FfmpegConverter
	auditLogger       audit.AuditLogger
	authMiddleware    *auth.AuthMiddleware
	processor         *processing.Processor
	importManager     *eh.ImportManager
	webhookPolicy     *outbound.HostPolicy
	syncPolicy        *outbound.HostPolicy
	webhookDispatcher *webhooks.Dispatcher
	syncWorker        *syncer.Worker
	eventListener     outbound.EntryEventListener
}

// initServices validates configuration, initializes dependencies, and starts background workers.
func initServices(ctx context.Context, cfg *config.Config, repo repository.Repository, storageProvider storage.StorageProvider, logger *slog.Logger) (*backgroundServices, error) {
	auditRetention, err := shared.ParseDuration(cfg.Logging.Audit.Retention)
	if err != nil {
		return nil, fmt.Errorf("failed to parse audit retention duration: %w", err)
	}

	serverCfg, err := cfg.GetServerConfig()
	if err != nil {
		return nil, fmt.Errorf("failed to parse server config: %w", err)
	}

	whCfg, err := cfg.GetWebhooksConfig()
	if err != nil {
		return nil, fmt.Errorf("failed to parse webhooks config: %w", err)
	}
	webhookPolicy := whCfg.HostPolicy

	syncCfg, err := cfg.GetSyncConfig()
	if err != nil {
		return nil, fmt.Errorf("failed to parse sync config: %w", err)
	}
	syncPolicy := syncCfg.HostPolicy
	instanceID, err := outbound.ResolveInstanceID(syncCfg.InstanceID, cfg.Database.Driver, syncPolicy.IsEnabled(), logger)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve sync instance_id: %w", err)
	}

	converter, err := ffmpeg.NewFFMPEGConverter(cfg.Media.FFmpegPath, cfg.Media.FFprobePath, logger)
	if err != nil {
		return nil, fmt.Errorf("failed to start media converter: %w", err)
	}

	hk := housekeeping.NewHouseKeeper(repo, storageProvider, logger, auditRetention)
	hk.StartScheduler(ctx)

	auditLogger := audit.NewAuditLogger(cfg.Logging.Audit.Enabled, cfg.Logging.Audit.Type, logger, repo)
	authMiddleware := auth.NewAuthMiddleware(repo, cfg.Auth.JWT.Secret)

	// Start workers with a non-SIGTERM context so HTTP requests and Processor.Shutdown
	// can finish draining and emitting events before closeServices shuts them down.
	var listeners []outbound.EntryEventListener

	var webhookDispatcher *webhooks.Dispatcher
	if webhookPolicy.IsEnabled() {
		webhookDispatcher = webhooks.NewDispatcher(repo, logger, webhooks.Config{
			HostPolicy:     webhookPolicy,
			Timeout:        whCfg.Timeout,
			MaxConcurrency: whCfg.MaxConcurrency,
			QueueSize:      whCfg.QueueSize,
		})
		webhookDispatcher.Start(context.Background())
		listeners = append(listeners, webhookDispatcher)
	}

	var syncWorker *syncer.Worker
	if syncPolicy.IsEnabled() {
		syncWorker = syncer.NewWorker(repo, storageProvider, logger, syncer.Config{
			HostPolicy:              syncPolicy,
			InstanceID:              instanceID,
			LocalVersion:            docs.SwaggerInfo.Version,
			Timeout:                 syncCfg.Timeout,
			MaxConcurrencyPerTarget: syncCfg.MaxConcurrencyPerTarget,
			PollInterval:            syncCfg.PollInterval,
		})
		syncWorker.Start(context.Background())
		listeners = append(listeners, syncWorker)
	}

	var eventListener outbound.EntryEventListener
	if len(listeners) > 0 {
		eventListener = outbound.NewCompositeListener(listeners...)
	}

	proc := processing.NewProcessor(repo, storageProvider, converter, serverCfg.NFfmpegAsync, serverCfg.NFfmpegTotal, logger)
	proc.EventListener = eventListener
	go proc.StartQueueMonitor(ctx)

	importManager := eh.NewImportManager(2)

	return &backgroundServices{
		logger:            logger,
		houseKeeper:       hk,
		mediaConverter:    converter,
		auditLogger:       auditLogger,
		authMiddleware:    authMiddleware,
		processor:         proc,
		importManager:     importManager,
		webhookPolicy:     webhookPolicy,
		syncPolicy:        syncPolicy,
		webhookDispatcher: webhookDispatcher,
		syncWorker:        syncWorker,
		eventListener:     eventListener,
	}, nil
}

// closeServices gracefully shuts down running background services in dependency order.
func (s *backgroundServices) closeServices() {
	if s == nil {
		return
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	logShutdownErr := func(name string, err error) {
		if err != nil && s.logger != nil {
			s.logger.Warn("Background service shutdown error", "service", name, "error", err)
		}
	}

	// Shut down producers sequentially before consumers so in-flight HTTP imports
	// and processing jobs can finish emitting webhook/sync events cleanly.
	if s.importManager != nil {
		logShutdownErr("importManager", s.importManager.Shutdown(shutdownCtx))
	}
	if s.processor != nil {
		logShutdownErr("processor", s.processor.Shutdown(shutdownCtx))
	}

	// Ensure consumers and cleanup still get a bounded grace window even if
	// producer draining consumed shutdownCtx, so houseKeeper waits for any
	// active releaseLockDetached call before repo.Close() runs.
	consumerCtx := shutdownCtx
	if consumerCtx.Err() != nil {
		var graceCancel context.CancelFunc
		consumerCtx, graceCancel = context.WithTimeout(context.Background(), 5*time.Second)
		defer graceCancel()
	}

	var wg sync.WaitGroup
	shutdownAsync := func(name string, fn func(context.Context) error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			logShutdownErr(name, fn(consumerCtx))
		}()
	}
	if s.webhookDispatcher != nil {
		shutdownAsync("webhookDispatcher", s.webhookDispatcher.Shutdown)
	}
	if s.syncWorker != nil {
		shutdownAsync("syncWorker", s.syncWorker.Shutdown)
	}
	if s.houseKeeper != nil {
		shutdownAsync("houseKeeper", s.houseKeeper.Shutdown)
	}
	wg.Wait()

	if s.mediaConverter != nil {
		logShutdownErr("mediaConverter", s.mediaConverter.Shutdown(consumerCtx))
	}
	if s.authMiddleware != nil {
		s.authMiddleware.Close()
	}
}
