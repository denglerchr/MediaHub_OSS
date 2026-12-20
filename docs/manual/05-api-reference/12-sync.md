---
sidebar_position: 12
title: Edge-to-Central Sync
---

# Edge → Central Synchronization Endpoints

Manage per-database one-way **Edge → Central** replication rules stored in `database_syncs`, backed by the durable outbound state table `entries_sync_out`.

---

## 🔁 Sync Semantics, Transfer & Safety Guarantees

* **Automatic Cursor Backfill & Catch-Up:**
  * Each sync rule tracks a single integer watermark `sync_cursor_id` in `database_syncs`.
  * Newly committed `"ready"` entries matching an enabled rule's optional `filter` (`FilterGroup`) are queued immediately in `entries_sync_out` (`status = 'pending'`).
  * Whenever an enabled rule has no pending rows ready to claim, `sync.Worker` automatically scans forward from `sync_cursor_id` in bounded primary-key chunks (window `5,000` IDs, up to `500` matching rows per transaction, stopping before any still-in-flight `processing`/`queued` entries) until caught up to `MAX(id)`. Because `entries_sync_out` uses idempotent inserts, bulk ZIP imports (`POST .../entries/import`), pause/resume periods, and full-database backfills are caught up automatically in the background without manual batching or duplicate uploads.
  * Subsequent entry edits (`entry.updated`) are not propagated. Deleting local entries, Edge housekeeping evictions, deleting a sync rule, or deleting the local database **never** deletes entries on Central.
* **Global Policy & Host Allowlist:** Governed by `sync.allowed_hosts` (empty disables outbound sync globally with `503 Service Unavailable` on `POST`/`PATCH`/`test`/`backfill`, while `GET` and `DELETE` remain active). Supports `["*"]` (or `"*:port"`) to allow all hosts, exact hostnames, wildcard subdomains (`*.internal`), globs, IPs, and CIDRs. `remote_url` and any HTTP redirects must use `http://` or `https://` and match `sync.allowed_hosts`.
* **Streaming Upload & Deduplication:** `sync.Worker` streams files directly from storage (avoiding whole-file RAM buffering), attaches any stored WebP preview in the `preview` multipart part, merges `static_fields` defaults (per-entry fields take precedence on collision), and sends `Idempotency-Key: <edge_instance_id>:<local_db_id>:<local_entry_id>` to `{remote_url}/api/database/{remote_database_id}/entry`.
* **FIFO Outage Resilience & Retries:** Queued and failed rows are dispatched oldest-first (`local_entry_id ASC`). Transient failures (`5xx`, timeouts, `429`, `409`) retry with capped exponential backoff + jitter; permanent `4xx` configuration/schema rejections stay `'failed'` until corrected (and optionally retried via `backfill?retry_failed=true`).
* **Local Cleanup & Secret Handling:** Deleting local entries immediately removes matching `entries_sync_out` rows. `api_key` is write-only — API responses expose only `api_key_hint` (e.g., `"srv_...42d5"`).
* **RBAC:** All sync endpoints require **`IsAdmin` (Global)** or **`can_admin` (Database Specific)** — plus **`scope_admin`** for API keys.

---

## `GET /api/database/{database_id}/syncs`

Lists all Edge → Central sync rules for a database along with live queue counts (`pending_count`, `in_progress_count`, `synced_count`, `failed_count`).

* **Role Required**: `IsAdmin` OR database `can_admin` (`scope_admin` required for API keys)
* **Path Parameters**: `database_id` (ULID, required)

### Response (`200 OK`)

```json
[
  {
    "id": "01J2C0ABCDEFGHJKMNPQRSTV01",
    "database_id": "01HGFB9Z5W7ABCDEFGHJKMNPQR",
    "name": "Central Anomaly Archive",
    "remote_url": "https://central.example.com",
    "remote_database_id": "01CENTRAL00000000000000001",
    "api_key_hint": "srv_...a1b2",
    "filter": {
      "operator": "and",
      "conditions": [
        { "field": "anomaly", "operator": "=", "value": true }
      ]
    },
    "static_fields": {
      "site": "plant-2",
      "line": "line-3"
    },
    "enabled": true,
    "sync_cursor_id": 415,
    "pending_count": 3,
    "in_progress_count": 1,
    "synced_count": 412,
    "failed_count": 0,
    "last_error": "",
    "last_error_at": null,
    "last_synced_at": 1780713700000,
    "created_at": 1780700000000,
    "updated_at": 1780713700000
  }
]
```

* **Errors**: `400 Bad Request`, `401 Unauthorized`, `403 Forbidden`, `404 Not Found`.

---

## `GET /api/database/{database_id}/sync/{syncID}`

Retrieves a single sync rule by ID along with its live queue statistics.

* **Role Required**: `IsAdmin` OR database `can_admin` (`scope_admin` required for API keys)
* **Path Parameters**: `database_id` (ULID), `syncID` (ULID)
* **Response (`200 OK`)**: Single sync rule object matching the schema above.
* **Errors**: `400 Bad Request`, `401 Unauthorized`, `403 Forbidden`, `404 Not Found`.

---

## `POST /api/database/{database_id}/sync`

Creates a new Edge → Central sync rule. When `backfill` is `true`, `sync_cursor_id` is initialized to `0` so the background worker automatically scans and replicates all existing matching `"ready"` entries in bounded chunks; when `false`, `sync_cursor_id` is initialized to the database's current maximum entry ID (`0` if empty).

* **Role Required**: `IsAdmin` OR database `can_admin` (`scope_admin` required for API keys)

### Request Body

```json
{
  "name": "Central Anomaly Archive",
  "remote_url": "https://central.example.com",
  "remote_database_id": "01CENTRAL00000000000000001",
  "api_key": "srv_24999781346090574ae1ea078b2c42d5",
  "filter": {
    "operator": "and",
    "conditions": [
      { "field": "anomaly", "operator": "=", "value": true }
    ]
  },
  "static_fields": {
    "site": "plant-2",
    "line": "line-3"
  },
  "enabled": true,
  "backfill": false
}
```

* `name` (string, required): Unique within `{database_id}` (`1..64` chars).
* `remote_url` (string, required): Central base URL matching `sync.allowed_hosts`. Immutable after creation.
* `remote_database_id` (string, required): Target Central database ULID. Immutable after creation.
* `api_key` (string, required): Central API key with `can_create` + `scope_create`.
* `filter` (object or `null`, optional): `FilterGroup` predicate.
* `static_fields` (object, optional): Static metadata fields (`string`, `number`, `boolean`, or `{latitude, longitude}`; reserved field names rejected).
* `enabled` (boolean, optional): Defaults to `true`.
* `backfill` (boolean, optional): Defaults to `false`.

### Response (`201 Created`)
Returns the created sync rule (`SyncResponse`, including `api_key_hint`, `sync_cursor_id`, `last_error`, `last_error_at`, and `last_synced_at`).

* **Errors**: `400 Bad Request`, `401 Unauthorized`, `403 Forbidden`, `404 Not Found`, `409 Conflict`, `503 Service Unavailable`.

---

## `PATCH /api/database/{database_id}/sync/{syncID}`

Partially updates mutable fields (`name`, `api_key`, `filter`, `static_fields`, `enabled`). `remote_url` and `remote_database_id` are immutable (`400 Bad Request` if altered). Omitting `api_key` retains the stored key.

* **Role Required**: `IsAdmin` OR database `can_admin` (`scope_admin` required for API keys)
* **Response (`200 OK`)**: Returns the updated sync rule object.
* **Errors**: `400 Bad Request`, `401 Unauthorized`, `403 Forbidden`, `404 Not Found`, `409 Conflict`, `503 Service Unavailable`.

---

## `DELETE /api/database/{database_id}/sync/{syncID}`

Deletes a sync rule and removes its local `entries_sync_out` rows. **Never deletes entries on Central.**

* **Role Required**: `IsAdmin` OR database `can_admin` (`scope_admin` required for API keys)
* **Response (`200 OK`)**:
  ```json
  {
    "message": "Sync target 'Central Anomaly Archive' (ID: 01J2C0ABCDEFGHJKMNPQRSTV01) was successfully deleted from database '01HGFB9Z5W7ABCDEFGHJKMNPQR'."
  }
  ```
* **Errors**: `400 Bad Request`, `401 Unauthorized`, `403 Forbidden`, `404 Not Found`.

---

## `POST /api/database/{database_id}/sync/{syncID}/test`

Validates Central reachability, API key permissions (`GET /api/me` checking effective `can_create` on `remote_database_id` or global `is_admin`), target database existence, per-media-type `config` compatibility warnings (flagging media types allowed on Edge that are disallowed on Central unless excluded by `filter`, and differing non-empty `auto_conversion` targets), custom/static field schema warnings (`GET /api/database/{remote_database_id}`), and target MediaHub major version compatibility (`GET /api/info`, emitting a warning if major versions differ).

* **Role Required**: `IsAdmin` OR database `can_admin` (`scope_admin` required for API keys)
* **Response (`200 OK`)**:
  ```json
  {
    "success": true,
    "latency_ms": 58,
    "remote_database_name": "Central_Quality_Inspections",
    "remote_version": "4.0.0",
    "can_create": true,
    "warnings": [],
    "error": ""
  }
  ```
* **Errors**: `400 Bad Request`, `401 Unauthorized`, `403 Forbidden`, `404 Not Found`, `503 Service Unavailable`.

---

## `POST /api/database/{database_id}/sync/{syncID}/backfill`

Resets `sync_cursor_id` (from optional `idstart`, defaulting to `0`), optionally resets all `'failed'` queue rows for `{syncID}` back to `'pending'`, and wakes `sync.Worker` to scan forward automatically in bounded chunks. Already-tracked rows in `entries_sync_out` are skipped automatically without creating duplicate uploads.

* **Role Required**: `IsAdmin` OR database `can_admin` (`scope_admin` required for API keys)
* **Query Parameters (Optional)**:
  * `idstart` (non-negative integer): Inclusive entry ID lower bound; sets `sync_cursor_id = max(0, idstart - 1)` (defaults to `0`).
  * `retry_failed` (boolean, default `false`): Resets all existing `'failed'` rows for `{syncID}` back to `'pending'`.
* **Response (`202 Accepted`)**:
  ```json
  {
    "sync_id": "01J2C0ABCDEFGHJKMNPQRSTV01",
    "sync_cursor_id": 0,
    "retried_failed_count": 2,
    "message": "Scheduled background backfill from sync cursor #0 and re-queued 2 failed entries."
  }
  ```
* **Errors**: `400 Bad Request`, `401 Unauthorized`, `403 Forbidden`, `404 Not Found`, `503 Service Unavailable`.

---

## `GET /api/database/{database_id}/sync/{syncID}/entries`

Returns paginated per-entry outbound sync state rows from `entries_sync_out` ordered by `local_entry_id ASC`.

* **Role Required**: `IsAdmin` OR database `can_admin` (`scope_admin` required for API keys)
* **Query Parameters (Optional)**:
  * `status`: Filter by `pending`, `in_progress`, `synced`, or `failed`.
  * `limit` (`1..1000`, default `50`), `offset` (`>= 0`, default `0`).
* **Response (`200 OK`)**:
  ```json
  [
    {
      "local_entry_id": 1042,
      "remote_entry_id": null,
      "remote_created_at": null,
      "status": "failed",
      "attempts": 4,
      "next_retry_at": 1780714200000,
      "last_error": "POST https://central.example.com/api/database/.../entry: dial tcp timeout"
    },
    {
      "local_entry_id": 1043,
      "remote_entry_id": 8821,
      "remote_created_at": 1780713699000,
      "status": "synced",
      "attempts": 1,
      "next_retry_at": null,
      "last_error": ""
    }
  ]
  ```
* **Errors**: `400 Bad Request`, `401 Unauthorized`, `403 Forbidden`, `404 Not Found`.
