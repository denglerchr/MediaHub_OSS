-- Migration: Add Webhooks, Edge->Central Sync, and Inbound Idempotency Tables (PostgreSQL)

-- +goose Up
CREATE TABLE IF NOT EXISTS database_webhooks (
    id VARCHAR(26) PRIMARY KEY NOT NULL,
    database_id VARCHAR(26) NOT NULL,
    name VARCHAR(64) NOT NULL CHECK(length(name) > 0 AND length(name) <= 64),
    url TEXT NOT NULL,
    events INTEGER NOT NULL DEFAULT 1 CHECK(events > 0),
    headers TEXT NOT NULL DEFAULT '{}',
    filter TEXT,
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    created_at BIGINT NOT NULL DEFAULT CAST(EXTRACT(EPOCH FROM CURRENT_TIMESTAMP) * 1000 AS BIGINT),
    updated_at BIGINT NOT NULL DEFAULT CAST(EXTRACT(EPOCH FROM CURRENT_TIMESTAMP) * 1000 AS BIGINT),

    FOREIGN KEY (database_id) REFERENCES databases(id) ON DELETE CASCADE,
    UNIQUE (database_id, name)
);

CREATE INDEX IF NOT EXISTS idx_database_webhooks_database_id ON database_webhooks(database_id);

CREATE TABLE IF NOT EXISTS database_syncs (
    id VARCHAR(26) PRIMARY KEY NOT NULL,
    database_id VARCHAR(26) NOT NULL,
    name VARCHAR(64) NOT NULL CHECK(length(name) > 0 AND length(name) <= 64),
    remote_url TEXT NOT NULL,
    remote_database_id VARCHAR(26) NOT NULL,
    api_key TEXT NOT NULL,
    api_key_hint VARCHAR(16) NOT NULL,
    filter TEXT,
    static_fields TEXT NOT NULL DEFAULT '{}',
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    sync_cursor_id BIGINT NOT NULL DEFAULT 0,
    last_error TEXT NOT NULL DEFAULT '',
    last_error_at BIGINT,
    last_synced_at BIGINT,
    created_at BIGINT NOT NULL DEFAULT CAST(EXTRACT(EPOCH FROM CURRENT_TIMESTAMP) * 1000 AS BIGINT),
    updated_at BIGINT NOT NULL DEFAULT CAST(EXTRACT(EPOCH FROM CURRENT_TIMESTAMP) * 1000 AS BIGINT),

    FOREIGN KEY (database_id) REFERENCES databases(id) ON DELETE CASCADE,
    UNIQUE (database_id, name)
);

CREATE INDEX IF NOT EXISTS idx_database_syncs_database_id ON database_syncs(database_id);

CREATE TABLE IF NOT EXISTS entries_sync_out (
    sync_id VARCHAR(26) NOT NULL,
    local_entry_id BIGINT NOT NULL,
    remote_entry_id BIGINT,
    remote_created_at BIGINT,
    status TEXT NOT NULL DEFAULT 'pending' CHECK(status IN ('pending', 'in_progress', 'synced', 'failed')),
    attempts INTEGER NOT NULL DEFAULT 0,
    next_retry_at BIGINT,
    last_error TEXT NOT NULL DEFAULT '',

    PRIMARY KEY (sync_id, local_entry_id),
    FOREIGN KEY (sync_id) REFERENCES database_syncs(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_entries_sync_out_queue
    ON entries_sync_out(sync_id, status, next_retry_at, local_entry_id);
CREATE INDEX IF NOT EXISTS idx_entries_sync_out_local_entry
    ON entries_sync_out(local_entry_id);

CREATE TABLE IF NOT EXISTS entries_idempotency (
    database_id VARCHAR(26) NOT NULL,
    idempotency_key VARCHAR(128) NOT NULL CHECK(length(idempotency_key) > 0 AND length(idempotency_key) <= 128),
    entry_id BIGINT,
    created_at BIGINT NOT NULL DEFAULT CAST(EXTRACT(EPOCH FROM CURRENT_TIMESTAMP) * 1000 AS BIGINT),

    PRIMARY KEY (database_id, idempotency_key),
    FOREIGN KEY (database_id) REFERENCES databases(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_entries_idempotency_entry
    ON entries_idempotency(database_id, entry_id);

-- +goose Down
DROP INDEX IF EXISTS idx_entries_idempotency_entry;
DROP TABLE IF EXISTS entries_idempotency;
DROP INDEX IF EXISTS idx_entries_sync_out_local_entry;
DROP INDEX IF EXISTS idx_entries_sync_out_queue;
DROP TABLE IF EXISTS entries_sync_out;
DROP INDEX IF EXISTS idx_database_syncs_database_id;
DROP TABLE IF EXISTS database_syncs;
DROP INDEX IF EXISTS idx_database_webhooks_database_id;
DROP TABLE IF EXISTS database_webhooks;
