package recovery

import "context"

// OutboundConsistency runs Phase 3 maintenance across entries_sync_out and entries_idempotency:
// removes orphaned rows for non-existent entries, resets stuck 'in_progress' sync rows
// back to 'pending', and cleans up stale in-flight idempotency placeholders.
func (s *RecoveryService) OutboundConsistency(ctx context.Context) error {
	report, err := s.repo.ReconcileOutboundTables(ctx, s.dryRun)
	if err != nil {
		return err
	}

	if report.UnsyncedSyncOrphansLogged > 0 {
		s.logger.Warn("Recovery found orphaned unsynced entries_sync_out rows without local entries",
			"unsynced_orphans", report.UnsyncedSyncOrphansLogged, "dryRun", s.dryRun)
	}

	s.logger.Info("\tSummary: Phase 3 (Sync & Idempotency Consistency)",
		"orphaned_sync_rows_removed", report.OrphanedSyncRowsRemoved,
		"stuck_in_progress_reset", report.StuckInProgressReset,
		"orphaned_idempotency_rows_removed", report.OrphanedIdempotencyRows,
		"stale_idempotency_placeholders_removed", report.StalePlaceholdersRemoved,
		"dryRun", s.dryRun,
	)
	return nil
}
