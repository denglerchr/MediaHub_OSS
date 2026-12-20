---
sidebar_position: 11
title: Database Webhooks
---

# Database Webhooks Endpoints

Manage per-database outbound webhook integrations stored in `database_webhooks`. Webhooks send lightweight, metadata-only HTTP `POST` JSON notifications to downstream receivers whenever matching entry lifecycle events commit.

---

## ⚙️ Global Policy, Events & Security

### Global Enablement & Host Policy
* Governed by `webhooks.allowed_hosts` in configuration (empty disables outbound webhooks globally). Supports `["*"]` (or `"*:port"`) to allow any target host, exact hostnames, wildcard subdomains (`*.internal`), glob patterns (`worker-*.internal`), IPs, and CIDR ranges (`10.0.0.0/8`).
* When globally disabled, `GET .../webhooks`, `GET .../webhook/{webhookID}`, and `DELETE .../webhook/{webhookID}` remain available for inspection and cleanup, while `POST`, `PATCH`, and `POST .../test` return **`503 Service Unavailable`**.
* Target URLs must use `http://` or `https://` and match `webhooks.allowed_hosts`. HTTP redirects (up to 10 hops) and `HTTP_PROXY` / `HTTPS_PROXY` environment proxies are supported, with redirect destinations also validated against `webhooks.allowed_hosts`.

### Supported Events
* `entry.ready` *(default when `events` is omitted on create)*: Fires after ingestion and any asynchronous media processing/preview generation commit `"ready"`.
* `entry.updated`: Fires on metadata/custom field edits (`PATCH /api/database/{database_id}/entry/{id}`) and preview modifications (`POST|PUT|DELETE .../preview`).
* `entry.failed` *(optional)*: Fires when asynchronous media conversion fails and marks the entry `"error"`. *(Preview-only failures on valid media still transition the entry to `"ready"` and emit `entry.ready`.)*
* Bulk ZIP imports (`POST /api/database/{database_id}/entries/import`) skip webhook dispatch by default.

### Filtering & Delivery Format
* Optional `filter` predicates reuse the `FilterGroup` schema and operator rules from [Entries Querying](./09-entries-querying.md) (`POST .../entries/search`), including `media_type` (`=`/`!=` with alias normalization) and all unified media fields (`width`, `height`, `duration`, `channels`). Deleted custom fields referenced in a filter evaluate to `false` at runtime, and saving (`POST`/`PATCH`) validates fields against the current schema.
* Outbound requests follow the Standard Webhooks header convention:
  * `webhook-id`: Delivery ULID (stable across retries).
  * `webhook-timestamp`: Integer **Unix epoch in seconds** when sent *(whereas JSON body timestamps use Unix milliseconds)*.
  * `Content-Type: application/json`
* Custom headers reject reserved keys (`webhook-id`, `webhook-timestamp`, `webhook-signature`, `Content-Type`, `Content-Length`, `Host` — case-insensitive), empty/invalid HTTP token names, and CR/LF characters (`400 Bad Request`).
* Events are dispatched asynchronously from a bounded in-memory channel (`webhooks.queue_size`) after transaction commit with best-effort exponential retries and no database delivery log table.
* **RBAC**: All webhook endpoints require **`IsAdmin` (Global)** or **`can_admin` (Database Specific)** — plus **`scope_admin`** when authenticating with an API key — because `GET` responses include configured `headers`.

### Outbound Payload Example

```json
{
  "event": "entry.ready",
  "delivery_id": "01J2B4K9M0PQRSTUVWXYZ12345",
  "timestamp": 1780713655123,
  "database_id": "01HGFB9Z5W7ABCDEFGHJKMNPQR",
  "entry": {
    "database_id": "01HGFB9Z5W7ABCDEFGHJKMNPQR",
    "id": 10232,
    "timestamp": 1780713653123,
    "created_at": 1780713655000,
    "updated_at": 1780713655123,
    "filesize": 8945000,
    "preview_filesize": 800,
    "media_type": "audio",
    "mime_type": "audio/flac",
    "filename": "my_song.wav",
    "status": "ready",
    "media_fields": {
      "duration": 150.2,
      "channels": 2
    },
    "custom_fields": {
      "artist": "Demo",
      "album": "Demo Album"
    }
  }
}
```

For synthetic test calls (`POST .../test`), `"event"` is `"webhook.test"` and `"entry"` is a sample metadata payload (`"id": 0`, `"filename": "webhook_test_sample"`, `"status": "ready"`, `"filesize": 0`, `"media_type": "generic"`, `"mime_type": "application/octet-stream"`).

---

## `GET /api/database/{database_id}/webhooks`

Lists all webhook configurations for a database, including per-instance in-memory runtime delivery status since server startup.

* **Role Required**: `IsAdmin` OR database `can_admin` (`scope_admin` required for API keys)
* **Path Parameters**: `database_id` (ULID, required)

### Response (`200 OK`)

```json
[
  {
    "id": "01J2A9Z8X7W6V5U4T3S2R1Q0P9",
    "database_id": "01HGFB9Z5W7ABCDEFGHJKMNPQR",
    "name": "Anomaly Inference",
    "url": "https://ml-worker.internal/hooks/mediahub",
    "events": ["entry.ready", "entry.updated"],
    "headers": {
      "X-Hook-Token": "my-shared-token"
    },
    "filter": {
      "operator": "and",
      "conditions": [
        { "field": "anomaly", "operator": "=", "value": true }
      ]
    },
    "enabled": true,
    "last_status_code": 200,
    "last_error": "",
    "last_error_at": null,
    "last_triggered_at": 1780713656000,
    "created_at": 1780700000000,
    "updated_at": 1780700000000
  }
]
```

> **Tip:** Comparing `last_error_at` (nullable Unix ms) against `last_triggered_at` indicates whether an error is still current or succeeded on a subsequent delivery.

* **Errors**: `400 Bad Request`, `401 Unauthorized`, `403 Forbidden`, `404 Not Found`.

---

## `GET /api/database/{database_id}/webhook/{webhookID}`

Retrieves a single webhook configuration by ID along with its in-memory runtime status.

* **Role Required**: `IsAdmin` OR database `can_admin` (`scope_admin` required for API keys)
* **Path Parameters**: `database_id` (ULID), `webhookID` (ULID)
* **Response (`200 OK`)**: Single webhook object matching the schema above.
* **Errors**: `400 Bad Request`, `401 Unauthorized`, `403 Forbidden`, `404 Not Found`.

---

## `POST /api/database/{database_id}/webhook`

Creates a new webhook for a database.

* **Role Required**: `IsAdmin` OR database `can_admin` (`scope_admin` required for API keys)

### Request Body

```json
{
  "name": "Anomaly Inference",
  "url": "https://ml-worker.internal/hooks/mediahub",
  "events": ["entry.ready", "entry.updated"],
  "headers": {
    "X-Hook-Token": "my-shared-token"
  },
  "filter": {
    "operator": "and",
    "conditions": [
      { "field": "anomaly", "operator": "=", "value": true }
    ]
  },
  "enabled": true
}
```

* `name` (string, required): Unique within `{database_id}` (`1..64` chars).
* `url` (string, required): `http://` or `https://` URL matching `webhooks.allowed_hosts`.
* `events` (array, optional): Non-empty unique subset of `["entry.ready", "entry.updated", "entry.failed"]`; defaults to `["entry.ready"]`.
* `headers` (object, optional): Additional static HTTP headers.
* `filter` (object or `null`, optional): `FilterGroup` predicate.
* `enabled` (boolean, optional): Defaults to `true`.

### Response (`201 Created`)
Returns the created webhook object.

* **Errors**: `400 Bad Request`, `401 Unauthorized`, `403 Forbidden`, `404 Not Found`, `409 Conflict` (duplicate name), `503 Service Unavailable` (webhooks disabled globally).

---

## `PATCH /api/database/{database_id}/webhook/{webhookID}`

Partially updates mutable fields (`name`, `url`, `events`, `headers`, `filter`, `enabled`) of an existing webhook. Omitted fields remain unchanged; `"filter": null` removes the filter predicate; `"headers": {}` clears custom headers.

* **Role Required**: `IsAdmin` OR database `can_admin` (`scope_admin` required for API keys)
* **Response (`200 OK`)**: Returns the updated webhook object.
* **Errors**: `400 Bad Request`, `401 Unauthorized`, `403 Forbidden`, `404 Not Found`, `409 Conflict`, `503 Service Unavailable`.

---

## `DELETE /api/database/{database_id}/webhook/{webhookID}`

Deletes a webhook configuration from the database.

* **Role Required**: `IsAdmin` OR database `can_admin` (`scope_admin` required for API keys)
* **Response (`200 OK`)**:
  ```json
  {
    "message": "Webhook 'Anomaly Inference' (ID: 01J2A9Z8X7W6V5U4T3S2R1Q0P9) was successfully deleted from database '01HGFB9Z5W7ABCDEFGHJKMNPQR'."
  }
  ```
* **Errors**: `400 Bad Request`, `401 Unauthorized`, `403 Forbidden`, `404 Not Found`.

---

## `POST /api/database/{database_id}/webhook/{webhookID}/test`

Synchronously sends a synthetic `webhook.test` delivery to the configured URL (even if `enabled` is `false`), enforcing `webhooks.allowed_hosts` and `webhooks.timeout`.

* **Role Required**: `IsAdmin` OR database `can_admin` (`scope_admin` required for API keys)
* **Response (`200 OK`)**:
  ```json
  {
    "success": true,
    "status_code": 200,
    "latency_ms": 42,
    "delivery_id": "01J2B50000000000000000TEST",
    "error": ""
  }
  ```
* **Errors**: `400 Bad Request`, `401 Unauthorized`, `403 Forbidden`, `404 Not Found`, `503 Service Unavailable`.
