package syncer

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/shared/outbound"
	"mediahub_oss/internal/storage"
)

const (
	// MaxBacklogPerRule caps total unsynced rows allowed before backfill rejects new queuing.
	MaxBacklogPerRule = 10000

	defaultSyncBaseBackoff = 2 * time.Second
	defaultSyncMaxBackoff  = 15 * time.Minute
)

// Config configures the Edge -> Central synchronization worker pool.
type Config struct {
	HostPolicy             *outbound.HostPolicy
	InstanceID             string
	Timeout                time.Duration // Dial, response-header, and stream idle timeout
	MaxConcurrencyPerTarget int
	PollInterval           time.Duration
	BaseBackoff            time.Duration // Optional test override
	MaxBackoff             time.Duration // Optional test override
}

// Worker replicates matching ready entries from local Edge databases to Central
// targets using entries_sync_out for outage durability and streaming I/O.
type Worker struct {
	repo       repo.Repository
	storage    storage.StorageProvider
	logger     *slog.Logger
	hostPolicy *outbound.HostPolicy
	httpClient *http.Client
	testClient *http.Client

	instanceID    string
	maxPerTarget  int
	pollInterval  time.Duration
	baseBackoff   time.Duration
	maxBackoff    time.Duration
	notifyCh      chan struct{}

	mu              sync.Mutex
	activeTargets   map[repo.ULID]int
	activeBackfills map[repo.ULID]struct{}

	workerCtx    context.Context
	workerCancel context.CancelFunc
	stopPollCh   chan struct{}
	wg           sync.WaitGroup
	shuttingDown atomic.Bool
	startOnce    sync.Once
	stopOnce     sync.Once
}

// NewWorker creates a new sync Worker. Call Start to run background replication.
func NewWorker(repository repo.Repository, store storage.StorageProvider, logger *slog.Logger, cfg Config) *Worker {
	if logger == nil {
		logger = slog.Default()
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	maxPerTarget := cfg.MaxConcurrencyPerTarget
	if maxPerTarget <= 0 {
		maxPerTarget = 2
	}
	pollInterval := cfg.PollInterval
	if pollInterval <= 0 {
		pollInterval = 30 * time.Second
	}
	baseBackoff := cfg.BaseBackoff
	if baseBackoff <= 0 {
		baseBackoff = defaultSyncBaseBackoff
	}
	maxBackoff := cfg.MaxBackoff
	if maxBackoff <= 0 {
		maxBackoff = defaultSyncMaxBackoff
	}
	policy := cfg.HostPolicy
	if policy == nil {
		policy, _ = outbound.NewHostPolicy(nil)
	}

	workerCtx, workerCancel := context.WithCancel(context.Background())
	return &Worker{
		repo:            repository,
		storage:         store,
		logger:          logger,
		hostPolicy:      policy,
		httpClient:      policy.NewSafeHTTPClient(timeout, true),  // idle timeout only for large streams
		testClient:      policy.NewSafeHTTPClient(timeout, false), // bounded request timeout for TestConnection
		instanceID:      cfg.InstanceID,
		maxPerTarget:    maxPerTarget,
		pollInterval:    pollInterval,
		baseBackoff:     baseBackoff,
		maxBackoff:      maxBackoff,
		notifyCh:      make(chan struct{}, 1),
		activeTargets:   make(map[repo.ULID]int),
		activeBackfills: make(map[repo.ULID]struct{}),
		stopPollCh:      make(chan struct{}),
		workerCtx:       workerCtx,
		workerCancel:    workerCancel,
	}
}

// IsEnabled reports whether outbound Edge -> Central sync is globally enabled.
func (w *Worker) IsEnabled() bool {
	return w != nil && w.hostPolicy.IsEnabled()
}

// InstanceID returns the resolved Edge instance identifier used in Idempotency-Key.
func (w *Worker) InstanceID() string {
	if w == nil {
		return ""
	}
	return w.instanceID
}

// Notify wakes the background coordinator loop non-blockingly.
func (w *Worker) Notify() {
	if w == nil || w.shuttingDown.Load() {
		return
	}
	select {
	case w.notifyCh <- struct{}{}:
	default:
	}
}

// TryAcquireBackfill claims the per-rule backfill lock, returning false if already running.
func (w *Worker) TryAcquireBackfill(syncID repo.ULID) bool {
	if w == nil {
		return true
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, exists := w.activeBackfills[syncID]; exists {
		return false
	}
	w.activeBackfills[syncID] = struct{}{}
	return true
}

// ReleaseBackfill releases the per-rule backfill lock.
func (w *Worker) ReleaseBackfill(syncID repo.ULID) {
	if w == nil {
		return
	}
	w.mu.Lock()
	delete(w.activeBackfills, syncID)
	w.mu.Unlock()
}

// Start runs the background coordinator loop until ctx cancels or Shutdown is called.
func (w *Worker) Start(ctx context.Context) {
	if w == nil {
		return
	}
	w.startOnce.Do(func() {
		w.wg.Add(1)
		go func() {
			defer w.wg.Done()
			w.runCoordinator(ctx)
		}()
	})
}

func (w *Worker) runCoordinator(ctx context.Context) {
	ticker := time.NewTicker(w.pollInterval)
	defer ticker.Stop()

	// Kick once on startup so previously queued rows resume immediately.
	w.dispatchEnabledTargets()

	for {
		select {
		case <-ctx.Done():
			w.shuttingDown.Store(true)
			return
		case <-w.stopPollCh:
			w.shuttingDown.Store(true)
			return
		case <-w.workerCtx.Done():
			w.shuttingDown.Store(true)
			return
		case <-w.notifyCh:
			w.dispatchEnabledTargets()
		case <-ticker.C:
			w.dispatchEnabledTargets()
		}
	}
}

// Shutdown stops scheduling new uploads, waits for active uploads to finish until
// ctx expires, and only then cancels remaining upload contexts.
func (w *Worker) Shutdown(ctx context.Context) error {
	if w == nil {
		return nil
	}
	w.stopOnce.Do(func() {
		w.shuttingDown.Store(true)
		close(w.stopPollCh)
	})

	done := make(chan struct{})
	go func() {
		w.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		w.workerCancel()
		return nil
	case <-ctx.Done():
		w.workerCancel()
		<-done
		return ctx.Err()
	}
}

func (w *Worker) HasUpdateSubscribers() bool { return false }

func (w *Worker) OnEntryUpdated(context.Context, repo.Database, repo.Entry) {}

func (w *Worker) OnEntryFailed(context.Context, repo.Database, repo.Entry) {}

// OnEntryReady queues matching enabled sync rules into entries_sync_out after commit.
func (w *Worker) OnEntryReady(ctx context.Context, db repo.Database, entry repo.Entry) {
	if !w.IsEnabled() || w.shuttingDown.Load() {
		return
	}

	lookupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	rules, err := w.repo.ListDatabaseSyncs(lookupCtx, db.ID)
	if err != nil {
		w.logger.Warn("Failed to list database sync rules on entry.ready", "database_id", db.ID, "entry_id", entry.ID, "error", err)
		return
	}

	queuedAny := false
	for _, rule := range rules {
		if !rule.Enabled {
			continue
		}
		if !outbound.MatchEntry(rule.Filter, entry, db.CustomFields) {
			continue
		}
		if err := w.repo.EnqueueSyncEntry(lookupCtx, rule.ID, entry.ID); err != nil {
			w.logger.Warn("Failed to enqueue sync entry", "sync_id", rule.ID, "database_id", db.ID, "entry_id", entry.ID, "error", err)
			continue
		}
		queuedAny = true
	}
	if queuedAny {
		w.Notify()
	}
}

func (w *Worker) dispatchEnabledTargets() {
	if !w.IsEnabled() || w.shuttingDown.Load() || w.workerCtx.Err() != nil {
		return
	}

	listCtx, cancel := context.WithTimeout(w.workerCtx, 5*time.Second)
	rules, err := w.repo.ListAllEnabledSyncs(listCtx)
	cancel()
	if err != nil {
		if w.workerCtx.Err() == nil {
			w.logger.Warn("Failed to list enabled sync rules", "error", err)
		}
		return
	}

	for _, rule := range rules {
		w.trySpawnTargetWorker(rule, true)
	}
}

func (w *Worker) trySpawnTargetWorker(rule repo.DatabaseSync, onlyIfIdle bool) {
	w.mu.Lock()
	if w.shuttingDown.Load() || w.workerCtx.Err() != nil {
		w.mu.Unlock()
		return
	}
	cur := w.activeTargets[rule.ID]
	if onlyIfIdle && cur > 0 {
		w.mu.Unlock()
		return
	}
	if cur >= w.maxPerTarget {
		w.mu.Unlock()
		return
	}
	w.activeTargets[rule.ID] = cur + 1
	w.wg.Add(1)
	w.mu.Unlock()

	go func() {
		defer func() {
			w.mu.Lock()
			if w.activeTargets[rule.ID] <= 1 {
				delete(w.activeTargets, rule.ID)
			} else {
				w.activeTargets[rule.ID]--
			}
			w.mu.Unlock()
			w.wg.Done()
		}()
		w.processRule(w.workerCtx, rule)
	}()
}
