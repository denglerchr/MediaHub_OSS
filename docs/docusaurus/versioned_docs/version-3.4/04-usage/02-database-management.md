---
sidebar_position: 2
title: Database Management
---

# Database Management

MediaHub organizes media assets into logical **Databases**. Each database defines a content media type, auto-conversion rules, housekeeping cleanup schedules, and custom metadata fields.

---

## ➕ Creating a Database

1. Click **Create Database** on the Databases dashboard.
2. Configure the database parameters:

### 1. General Configuration
* **Name**: Display label for the database (1–100 characters).
* **Content Type**:
  * `image`: Image assets.
  * `audio`: Audio tracks and microphone recordings.
  * `video`: Video clips.
  * `file`: Unstructured files or arbitrary binary documents.

### 2. Processing & Transcoding
* **Create Previews**: Check to generate WebP thumbnails (`.webp`) automatically on entry ingestion (supported for `image`, `video`, and `audio` databases).
* **Auto Conversion**:
  * Images: `image/avif`, `image/jpeg`, `image/webp`, or none (original).
  * Audio: `audio/flac`, `audio/opus`, or none (original).
  * Video: `video/mp4`, `video/webm`, or none (original).
* **Max Queued Entries (`n_max_queued`)**: Maximum number of entries queued for background processing when all FFmpeg worker slots are busy (`0` disables queueing).

### 3. Housekeeping Configuration
Background housekeeping runs periodically per database based on these rules:
* **Interval**: Run frequency (e.g. `1h` for hourly, `24h` for daily).
* **Disk Space Limit**: Max disk space allocation (e.g. `100G`, `1T`). Set to `0` to disable space-based purging.
* **Max Entry Age**: Max age of entries before deletion (e.g. `30d`, `365d`). Set to `0` (default) to disable age-based purging.

---

## 🏷️ Custom Metadata Fields

You can attach typed custom fields to a database. Every entry uploaded to the database will store these fields, and MediaHub indexes them for high-performance querying.

### Available Field Types:
* `TEXT`: String metadata (e.g. camera location, operator name, description).
* `INTEGER`: Whole numbers (e.g. sample count, error code).
* `REAL`: Floating-point values (e.g. confidence score, temperature).
* `BOOLEAN`: Flag (`true`/`false`).
* `COORDINATE` *(New in v3.2)*: Geographic location stored as a latitude/longitude pair (e.g. GPS capture position). Entered in the UI as two numeric inputs (`-90…90` / `-180…180`), displayed as `📍 lat, lng` with an OpenStreetMap link, and filterable with a bounding-box (`in box`) filter. In the API it is represented as `{ "latitude": 48.137154, "longitude": 11.576124 }`.

### Indexing:
Check **Is Indexed** when defining a custom field to enable fast index-accelerated filtering (e.g., `confidence_score > 0.85`).

> **Note:** Custom field names cannot collide (case-insensitively) with reserved standard or media field names (`id`, `status`, `timestamp`, `filename`, `filesize`, `mime_type`, `width`, `height`, `duration`, `channels`, `created_at`, `updated_at`, `preview_filesize`).

---

## ⚙️ Database Settings Overview *(Updated in v3.4)*

The **Database Settings** page keeps **Statistics** (`Entry Count`, `Total Disk Space`) pinned at the top and groups all configuration panels into collapsible sections so large schemas stay easy to navigate:

* **General & Media Configuration** *(expanded by default)*: Database name, queue limit (`n_max_queued`), content type, auto-conversion/preview options, and housekeeping rules.
* **Custom Metadata Fields**: Add, rename, index, or remove custom metadata columns.
* **Webhooks** *(Admin / `can_admin`)*: Configure outbound event notifications and `FilterGroup` predicates in a dedicated modal.
* **Sync Targets (Edge → Central)** *(Admin / `can_admin`)*: Configure upstream replication rules, inspect outbound queue state and scan cursor, and rewind or retry backfills.
* **Data Management** *(Upload / `can_create`)*: Import ZIP archives into the database.
* **Danger Zone** *(Global Admin)*: Permanently delete the database.

For step-by-step instructions on configuring webhooks and Edge → Central sync targets, see [Webhooks & Edge Sync](./07-webhooks-and-sync.md).
