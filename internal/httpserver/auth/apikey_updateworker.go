package auth

import (
	"context"
	"log"
	"mediahub_oss/internal/repository"
	"time"
)

const lastUsedFlushTimeout = 5 * time.Second

// apiKeyUpdateWorker runs in the background, debouncing API key and share link
// last_used_at updates and flushing them every 5 seconds or upon shutdown.
func (am *AuthMiddleware) apiKeyUpdateWorker() {
	defer close(am.doneChan)

	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	pendingAPIKeys := make(map[repository.ULID]time.Time)
	pendingShareLinks := make(map[repository.ULID]time.Time)

	flush := func() {
		if am.Repo == nil || (len(pendingAPIKeys) == 0 && len(pendingShareLinks) == 0) {
			clear(pendingAPIKeys)
			clear(pendingShareLinks)
			return
		}

		ctx, cancel := context.WithTimeout(context.Background(), lastUsedFlushTimeout)
		defer cancel()

		for keyID, usedAt := range pendingAPIKeys {
			if err := am.Repo.UpdateAPIKeyLastUsed(ctx, keyID, time.Since(usedAt)); err != nil {
				log.Printf("Failed to update last_used_at for api_key %s: %v", keyID, err)
			}
		}
		clear(pendingAPIKeys)

		for shareID, usedAt := range pendingShareLinks {
			if err := am.Repo.UpdateDatabaseShareLinkLastUsed(ctx, shareID, time.Since(usedAt)); err != nil {
				log.Printf("Failed to update last_used_at for share_link %s: %v", shareID, err)
			}
		}
		clear(pendingShareLinks)
	}

	drainAndFlush := func() {
		for {
			select {
			case req := <-am.apiKeyUpdateChan:
				pendingAPIKeys[req.ID] = req.UsedAt
			case req := <-am.shareLinkUpdateChan:
				pendingShareLinks[req.ID] = req.UsedAt
			default:
				flush()
				return
			}
		}
	}

	for {
		select {
		case <-am.stopChan:
			drainAndFlush()
			return

		case req := <-am.apiKeyUpdateChan:
			pendingAPIKeys[req.ID] = req.UsedAt

		case req := <-am.shareLinkUpdateChan:
			pendingShareLinks[req.ID] = req.UsedAt

		case <-ticker.C:
			flush()
		}
	}
}
