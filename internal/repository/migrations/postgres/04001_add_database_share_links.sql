-- Migration: Add Database Share Links Table (PostgreSQL)

-- +goose Up
CREATE TABLE IF NOT EXISTS database_share_links (
    id VARCHAR(26) PRIMARY KEY NOT NULL,
    database_id VARCHAR(26) NOT NULL,
    name VARCHAR(64) NOT NULL CHECK(length(name) > 0 AND length(name) <= 64),
    token VARCHAR(64) UNIQUE NOT NULL,
    created_at BIGINT NOT NULL DEFAULT CAST(EXTRACT(EPOCH FROM CURRENT_TIMESTAMP) * 1000 AS BIGINT),
    expires_at BIGINT NOT NULL CHECK(expires_at > 0),
    last_used_at BIGINT,

    FOREIGN KEY (database_id) REFERENCES databases(id) ON DELETE CASCADE,
    UNIQUE (database_id, name)
);

CREATE INDEX IF NOT EXISTS idx_database_share_links_database_id ON database_share_links(database_id);
CREATE INDEX IF NOT EXISTS idx_database_share_links_expires_at ON database_share_links(expires_at);

-- +goose Down
DROP INDEX IF EXISTS idx_database_share_links_expires_at;
DROP INDEX IF EXISTS idx_database_share_links_database_id;
DROP TABLE IF EXISTS database_share_links;
