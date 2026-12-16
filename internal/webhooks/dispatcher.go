package webhooks

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	repo "mediahub_oss/internal/repository"
	"mediahub_oss/internal/shared/outbound"
	"mediahub_oss/internal/shared/ulid"
)

// Dispatcher consumes matching entry events over a bounded in-memory channel
// and delivers HTTP POST webhooks with zero per-event DB writes.
type Dispatcher struct {
	repo       repo.Repository
	logger     *slog.Logger
	hostPolicy *outbound.HostPolicy
	httpClient *http.Client
	queue      chan webhookJob

	maxWorkers  int
	baseBackoff time.Duration
	maxBackoff  time.Duration

	mu           sync.RWMutex
	runtimeStats map[repo.ULID]RuntimeStatus

	workerCtx    context.Context
	workerCancel context.CancelFunc
	wg           sync.WaitGroup
	shuttingDown atomic.Bool
	startOnce    sync.Once
	stopOnce     sync.Once
}

// NewDispatcher creates an in-memory webhook Dispatcher. Call Start to launch workers.
func NewDispatcher(repository repo.Repository, logger *slog.Logger, cfg Config) *Dispatcher {
	if logger == nil {
		logger = slog.Default()
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	concurrency := cfg.MaxConcurrency
	if concurrency <= 0 {
		concurrency = 2
	}
	queueSize := cfg.QueueSize
	if queueSize <= 0 {
		queueSize = 128
	}
	baseBackoff := cfg.BaseBackoff
	if baseBackoff <= 0 {
		baseBackoff = defaultBaseBackoff
	}
	maxBackoff := cfg.MaxBackoff
	if maxBackoff <= 0 {
		maxBackoff = defaultMaxBackoff
	}
	policy := cfg.HostPolicy
	if policy == nil {
		policy, _ = outbound.NewHostPolicy(nil)
	}

	workerCtx, workerCancel := context.WithCancel(context.Background())
	return &Dispatcher{
		repo:         repository,
		logger:       logger,
		hostPolicy:   policy,
		httpClient:   policy.NewSafeHTTPClient(timeout, false),
		queue:        make(chan webhookJob, queueSize),
		maxWorkers:   concurrency,
		baseBackoff:  baseBackoff,
		maxBackoff:   maxBackoff,
		runtimeStats: make(map[repo.ULID]RuntimeStatus),
		workerCtx:    workerCtx,
		workerCancel: workerCancel,
	}
}

// IsEnabled reports whether outbound webhooks are globally enabled.
func (d *Dispatcher) IsEnabled() bool {
	return d != nil && d.hostPolicy.IsEnabled()
}

// Start launches the fixed-size in-memory webhook worker goroutines.
func (d *Dispatcher) Start(ctx context.Context) {
	if d == nil {
		return
	}
	d.startOnce.Do(func() {
		go func() {
			select {
			case <-ctx.Done():
				d.stopAccepting()
			case <-d.workerCtx.Done():
			}
		}()
		for i := 0; i < d.maxWorkers; i++ {
			d.wg.Add(1)
			go d.runWorker()
		}
	})
}

func (d *Dispatcher) stopAccepting() {
	d.stopOnce.Do(func() {
		d.mu.Lock()
		d.shuttingDown.Store(true)
		close(d.queue)
		d.mu.Unlock()
	})
}

// Shutdown drains queued webhook events cleanly until ctx expires, then cancels
// any remaining in-flight HTTP attempts.
func (d *Dispatcher) Shutdown(ctx context.Context) error {
	if d == nil {
		return nil
	}
	d.stopAccepting()

	done := make(chan struct{})
	go func() {
		d.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		d.workerCancel()
		return nil
	case <-ctx.Done():
		d.workerCancel()
		<-done
		return ctx.Err()
	}
}

func (d *Dispatcher) HasUpdateSubscribers() bool {
	return d.IsEnabled()
}

func (d *Dispatcher) OnEntryReady(ctx context.Context, db repo.Database, entry repo.Entry) {
	d.dispatchEvent(ctx, db, entry, repo.WebhookEventEntryReady, repo.WebhookEventNameReady)
}

func (d *Dispatcher) OnEntryUpdated(ctx context.Context, db repo.Database, entry repo.Entry) {
	d.dispatchEvent(ctx, db, entry, repo.WebhookEventEntryUpdated, repo.WebhookEventNameUpdated)
}

func (d *Dispatcher) OnEntryFailed(ctx context.Context, db repo.Database, entry repo.Entry) {
	d.dispatchEvent(ctx, db, entry, repo.WebhookEventEntryFailed, repo.WebhookEventNameFailed)
}

func (d *Dispatcher) dispatchEvent(ctx context.Context, db repo.Database, entry repo.Entry, eventBit repo.WebhookEventMask, eventName string) {
	if !d.IsEnabled() || d.shuttingDown.Load() {
		return
	}

	lookupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	webhooks, err := d.repo.ListDatabaseWebhooks(lookupCtx, db.ID)
	if err != nil {
		d.logger.Warn("Failed to list database webhooks for event dispatch", "database_id", db.ID, "event", eventName, "error", err)
		return
	}
	if len(webhooks) == 0 {
		return
	}

	payloadEntry := entryToPayload(db.ID, entry)
	for _, wh := range webhooks {
		if !wh.Enabled || !wh.Events.HasEvent(eventBit) {
			continue
		}
		if !outbound.MatchEntry(wh.Filter, entry, db.CustomFields) {
			continue
		}
		if err := d.hostPolicy.ValidateURL(wh.URL); err != nil {
			d.logger.Warn("Skipping webhook dispatch blocked by host policy", "webhook_id", wh.ID, "database_id", db.ID, "error", err)
			d.recordOutcome(wh.ID, 0, err.Error(), time.Now())
			continue
		}

		job := webhookJob{
			webhook:    wh,
			deliveryID: ulid.New().String(),
			eventName:  eventName,
			databaseID: db.ID.String(),
			entry:      payloadEntry,
		}
		d.enqueueJob(job)
	}
}

func (d *Dispatcher) enqueueJob(job webhookJob) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.shuttingDown.Load() {
		return
	}

	select {
	case d.queue <- job:
	default:
		d.logger.Warn("Webhook in-memory queue full; dropping event",
			"webhook_id", job.webhook.ID, "database_id", job.databaseID, "event", job.eventName, "entry_id", job.entry.ID)
	}
}

func (d *Dispatcher) runWorker() {
	defer d.wg.Done()
	for job := range d.queue {
		d.deliverWithRetry(job)
	}
}

func (d *Dispatcher) recordOutcome(webhookID repo.ULID, statusCode int, errMsg string, ts time.Time) {
	if d == nil {
		return
	}
	nowMs := ts.UnixMilli()

	d.mu.Lock()
	defer d.mu.Unlock()

	cur := d.runtimeStats[webhookID]
	cur.LastStatusCode = statusCode
	cur.LastTriggeredAt = nowMs
	if errMsg != "" {
		cur.LastError = errMsg
		cur.LastErrorAt = nowMs
	} else {
		cur.LastError = ""
	}
	d.runtimeStats[webhookID] = cur
}

// GetRuntimeStatus returns the in-memory runtime delivery status for webhookID.
func (d *Dispatcher) GetRuntimeStatus(webhookID repo.ULID) RuntimeStatus {
	if d == nil {
		return RuntimeStatus{}
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.runtimeStats[webhookID]
}

// ClearRuntimeStatus removes in-memory runtime diagnostics when a webhook is deleted.
func (d *Dispatcher) ClearRuntimeStatus(webhookID repo.ULID) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.runtimeStats, webhookID)
}
