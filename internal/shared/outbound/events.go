package outbound

import (
	"context"

	repo "mediahub_oss/internal/repository"
)

// EntryEventListener receives post-commit entry lifecycle notifications from
// the processing pipeline and HTTP entry/preview handlers. Implementations must
// treat calls as non-blocking (or fast) and never panic on canceled contexts.
type EntryEventListener interface {
	OnEntryReady(ctx context.Context, db repo.Database, entry repo.Entry)
	OnEntryUpdated(ctx context.Context, db repo.Database, entry repo.Entry)
	OnEntryFailed(ctx context.Context, db repo.Database, entry repo.Entry)
	// HasUpdateSubscribers allows handlers like preview mutations to avoid loading
	// the full entry row from the database when no listener handles updates.
	HasUpdateSubscribers() bool
}

// CompositeListener fans out post-commit entry lifecycle events to zero or more listeners.
type CompositeListener struct {
	listeners []EntryEventListener
}

// NewCompositeListener combines non-nil EntryEventListeners.
func NewCompositeListener(listeners ...EntryEventListener) *CompositeListener {
	filtered := make([]EntryEventListener, 0, len(listeners))
	for _, l := range listeners {
		if l != nil {
			filtered = append(filtered, l)
		}
	}
	return &CompositeListener{listeners: filtered}
}

func (c *CompositeListener) OnEntryReady(ctx context.Context, db repo.Database, entry repo.Entry) {
	for _, l := range c.listeners {
		l.OnEntryReady(ctx, db, entry)
	}
}

func (c *CompositeListener) OnEntryUpdated(ctx context.Context, db repo.Database, entry repo.Entry) {
	for _, l := range c.listeners {
		l.OnEntryUpdated(ctx, db, entry)
	}
}

func (c *CompositeListener) OnEntryFailed(ctx context.Context, db repo.Database, entry repo.Entry) {
	for _, l := range c.listeners {
		l.OnEntryFailed(ctx, db, entry)
	}
}

func (c *CompositeListener) HasUpdateSubscribers() bool {
	for _, l := range c.listeners {
		if l.HasUpdateSubscribers() {
			return true
		}
	}
	return false
}
