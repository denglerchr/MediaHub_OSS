---
sidebar_position: 7
title: Webhooks & Edge Sync
---

# Webhooks & Edge → Central Sync

Starting in **v3.4**, MediaHub supports two per-database outbound automation pipelines:
* **Event Webhooks**: Push lightweight metadata notifications to external HTTP services (such as ML inference workers or alerting hooks).
* **Edge → Central Sync**: Replicate full matching entries (metadata, raw file, and WebP preview) one-way from an edge MediaHub node to a central MediaHub instance.

Both features are managed under **Database Settings** using collapsible sections and modal dialogs.

---

## ⚙️ 1. Prerequisites & Global Enablement

Both outbound features are **disabled by default** until an administrator configures `webhooks.allowed_hosts` / `sync.allowed_hosts` in `config.toml` or via environment variables (`["*"]` permits any target host, or specify exact hostnames, `*.internal`, globs, IPs, and CIDRs):

```toml
[webhooks]
# Empty disables webhooks globally; set ["*"] to allow all targets
allowed_hosts = ["ml-worker.internal", "10.20.0.0/16"]

[sync]
# Empty disables Edge -> Central sync globally; set ["*"] to allow all targets
allowed_hosts = ["central.example.com", "10.0.0.0/8"]
# Optional on SQLite (falls back to hardware machine ID); required on PostgreSQL
instance_id = ""
```

When an `allowed_hosts` list is empty:
* The corresponding **Webhooks** or **Sync Targets** section in **Database Settings** displays a **`Globally Disabled`** badge and disables creating, editing, testing, or toggling rules.
* Existing configurations can still be inspected or deleted, and any queued/retry sync inspection stays accessible.

---

## 🔔 2. Configuring Webhooks

Webhooks notify external receivers when entries finish ingestion/processing (`entry.ready`), are updated (`entry.updated`), or fail background media conversion (`entry.failed`).

### Creating or Editing a Webhook

1. Open your database → **Settings** → expand **Webhooks** (requires Global Admin or database `can_admin`).
2. Click **+ Add Webhook**.
3. Fill in the webhook modal:
   * **Name**: Unique label within this database (`1..64` characters).
   * **Status**: Enable or pause deliveries (`Enabled` / `Disabled`).
   * **Receiver URL**: `http://` or `https://` target matching `webhooks.allowed_hosts`.
   * **Subscribed Events**: Select one or more of:
     * `entry.ready` *(default)*: Fires when an upload finishes processing (including background preview generation) and reaches `"ready"`.
     * `entry.updated`: Fires on metadata/custom field edits (`PATCH`) or preview changes.
     * `entry.failed`: Fires when asynchronous conversion fails and marks the entry `"error"`.
   * **Custom Headers** *(optional)*: Static headers (e.g., `X-Hook-Token` or `Authorization`). Reserved headers (`webhook-id`, `webhook-timestamp`, `webhook-signature`, `Content-Type`, `Content-Length`, `Host`) cannot be overridden.
   * **Event Filter** *(optional)*: Build an `AND`/`OR` `FilterGroup` predicate using Custom Fields (including `COORDINATE` `in box`), Media Fields, and Standard Fields. Leave empty to fire on all entries for the selected events.
4. Click **Create Webhook**.

### Testing & Monitoring Deliveries

* Click **Test** on any webhook card to synchronously send a synthetic `webhook.test` payload and verify receiver reachability and HTTP status code + latency.
* Each card displays the last delivery HTTP status, timestamp, and any active failure message (`last_error` / `last_error_at`).
* Bulk ZIP imports skip webhook dispatch by default to prevent flooding receivers during archive ingestion.

### Webhook Receiver Contract

Every delivery is an HTTP `POST` with:
* `webhook-id`: Unique delivery ULID (preserved across retries so receivers can deduplicate).
* `webhook-timestamp`: Unix timestamp in **seconds** when the attempt was sent.
* `Content-Type: application/json`
* Metadata-only JSON body (`event`, `delivery_id`, `timestamp`, `database_id`, `entry`) — raw media bytes are never sent.

:::note Best-Effort In-Memory Delivery
Webhook events are buffered in a bounded per-instance memory channel (`webhooks.queue_size`, default `128`) and dispatched after DB commits with short retries. Under prolonged receiver outages exceeding the buffer, dropped deliveries are logged as warnings.
:::

---

## 🔁 3. Configuring Edge → Central Sync

Edge → Central Sync connects an edge MediaHub node to a central MediaHub database. Replication is **create-only and never deletes** entries on Central — even if local Edge housekeeping later evicts old entries to free disk space.

### Step A: Prepare the Central Server

1. On **Central**, ensure a destination database exists that **allows the replicated media types** (`config.<media_type>.allowed = true`) and has matching **Custom Fields** schema (names and types).
2. Create a **Service Account** user on Central with **`can_create`** permission on that destination database.
3. Generate an **API Key** for that Service Account with the **`scope_create`** scope enabled and copy the `srv_...` secret.

### Step B: Create a Sync Target on Edge

1. On **Edge**, open your database → **Settings** → expand **Sync Targets (Edge → Central)**.
2. Click **+ Add Sync Target**.
3. Configure the sync rule:
   * **Name**: Unique display label within this Edge database (`1..64` characters).
   * **Remote URL**: Base URL of the Central instance (including reverse-proxy base path if used), matching `sync.allowed_hosts`. **Immutable after creation.**
   * **Remote Database ID**: 26-character ULID of the target Central database. **Immutable after creation.**
   * **Central API Key**: The Central `srv_...` key (write-only; only a masked `api_key_hint` is stored visibly; leave blank when editing unless rotating the key).
   * **Backfill existing ready entries** *(optional on create)*: Sets the rule's scan cursor (`sync_cursor_id`) to `0` so the background worker automatically scans and uploads all matching `"ready"` entries in bounded chunks (`id ASC`). Leave unchecked to synchronize only newly ready entries after creation.
   * **Static Attribution Fields** *(optional)*: Extra fields such as `site = "plant-2"` merged into uploaded `metadata.custom_fields`. Per-entry custom fields take precedence on key collisions.
   * **Entry Selection Filter** *(optional)*: Build an `AND`/`OR` `FilterGroup` using Custom Fields, Standard Fields (including `media_type` — e.g., `media_type = image` to sync only images from a mixed-media database), and all unified Media Fields (`width`, `height`, `duration`, `channels`). Leave empty to replicate all ready entries.
4. Click **Create Sync Target**.

### Step C: Verify Connectivity, Schema & Queue State

* **Test**: Runs read-only checks against Central (`GET /api/me`, `GET /api/database/{remote_database_id}`, and `GET /api/info`), confirming effective `can_create` permissions, per-media-type configuration compatibility warnings (disallowed media types on Central unless excluded by the sync rule's `filter`, and differing non-empty `auto_conversion` targets), schema compatibility warnings for missing custom/static fields, major MediaHub version warnings (e.g., syncing `4.x` to `3.x`), and round-trip latency.
* **Pause / Enable**: Stops or resumes background dispatch and auto-queuing of new entries while preserving queue rows and `sync_cursor_id`. When re-enabled, `sync.Worker` automatically catches up any entries created or imported while paused.
* **Queue / Backfill**: Opens a modal to inspect per-entry outbound status (`pending`, `in_progress`, `synced`, `failed`) along with the current `sync_cursor_id`, rewind the scan cursor (`idstart`), or reset `'failed'` rows back to `'pending'` (`retry_failed`) for background catch-up.

:::tip Outage Resilience & Local Cleanup
* `sync.Worker` processes queued entries in **FIFO (`local_entry_id ASC`)** order with bounded per-target concurrency, deterministic `Idempotency-Key` headers (avoiding duplicate entries after mid-response drops), and stream idle timeouts (`sync.timeout`).
* Deleting entries locally (manually or via Edge housekeeping) immediately clears corresponding local `entries_sync_out` rows, while **never** removing uploaded entries from Central.
* Running `./mediahub recovery` resets stuck `'in_progress'` sync rows back to `'pending'` and removes orphaned sync rows whose local entries no longer exist.
:::
