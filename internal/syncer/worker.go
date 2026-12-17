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
	// DefaultCursorWindowSize bounds the primary-key range inspected per AdvanceSyncCursor query.
	DefaultCursorWindowSize int64 = 5000
	// DefaultCursorBatchLimit caps how many matching ready entry IDs are inserted per cursor scan.
	DefaultCursorBatchLimit = 500

	defaultEmptyWindowYield = 10 * time.Millisecond
	defaultSyncBaseBackoff  = 2 * time.Second
	defaultSyncMaxBackoff   = 15 * time.Minute
)

// Config configures the Edge -> Central synchronization worker pool.
type Config struct {
	HostPolicy              *outbound.HostPolicy
	InstanceID              string
	LocalVersion            string
	Timeout                 time.Duration // Dial, response-header, and stream idle timeout
	MaxConcurrencyPerTarget int
	PollInterval            time.Duration
	CursorWindowSize        int64         // Optional override (defaults to DefaultCursorWindowSize)
	CursorBatchLimit        int           // Optional override (defaults to DefaultCursorBatchLimit)
	BaseBackoff             time.Duration // Optional test override
	MaxBackoff              time.Duration // Optional test override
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

	instanceID       string
	localVersion     string
	maxPerTarget     int
	pollInterval     time.Duration
	cursorWindowSize int64
	cursorBatchLimit int
	baseBackoff      time.Duration
	maxBackoff       time.Duration
	notifyCh         chan struct{}

	mu              sync.Mutex
	activeTargets   map[repo.ULID]int
	scanningTargets map[repo.ULID]bool
	recheckTargets  map[repo.ULID]bool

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

	cursorWindowSize := cfg.CursorWindowSize
	if cursorWindowSize <= 0 {
		cursorWindowSize = DefaultCursorWindowSize
	}
	cursorBatchLimit := cfg.CursorBatchLimit
	if cursorBatchLimit <= 0 {
		cursorBatchLimit = DefaultCursorBatchLimit
	}
	workerCtx, workerCancel := context.WithCancel(context.Background())
	return &Worker{
		repo:             repository,
		storage:          store,
		logger:           logger,
		hostPolicy:       policy,
		httpClient:       policy.NewSafeHTTPClient(timeout, true),  // idle timeout only for large streams
		testClient:       policy.NewSafeHTTPClient(timeout, false), // bounded request timeout for TestConnection
		instanceID:       cfg.InstanceID,
		localVersion:     cfg.LocalVersion,
		maxPerTarget:     maxPerTarget,
		pollInterval:     pollInterval,
		cursorWindowSize: cursorWindowSize,
		cursorBatchLimit: cursorBatchLimit,
		baseBackoff:      baseBackoff,
		maxBackoff:       maxBackoff,
		notifyCh:         make(chan struct{}, 1),
		activeTargets:    make(map[repo.ULID]int),
		scanningTargets:  make(map[repo.ULID]bool),
		recheckTargets:   make(map[repo.ULID]bool),
		stopPollCh:       make(chan struct{}),
		workerCtx:        workerCtx,
		workerCancel:     workerCancel,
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

func (w *Worker) tryBeginScan(syncID repo.ULID) bool {
	if w == nil {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.scanningTargets[syncID] {
		return false
	}
	w.scanningTargets[syncID] = true
	return true
}

func (w *Worker) endScan(syncID repo.ULID) {
	if w == nil {
		return
	}
	w.mu.Lock()
	delete(w.scanningTargets, syncID)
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
		w.recheckTargets[rule.ID] = true
		w.mu.Unlock()
		return
	}
	if cur >= w.maxPerTarget {
		w.mu.Unlock()
		return
	}
	delete(w.recheckTargets, rule.ID)
	w.activeTargets[rule.ID] = cur + 1
	w.wg.Add(1)
	w.mu.Unlock()

	go func() {
		defer func() {
			var shouldNotify bool
			w.mu.Lock()
			if w.activeTargets[rule.ID] <= 1 {
				delete(w.activeTargets, rule.ID)
				if w.recheckTargets[rule.ID] {
					delete(w.recheckTargets, rule.ID)
					shouldNotify = true
				}
			} else {
				w.activeTargets[rule.ID]--
			}
			w.mu.Unlock()
			if shouldNotify {
				w.Notify()
			}
			w.wg.Done()
		}()
		w.processRule(w.workerCtx, rule)
	}()
}
