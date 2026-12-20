---
sidebar_position: 2
title: Database Management
---

# Database Management

MediaHub organizes media assets into logical **Databases**. Every database can store any combination of media types (`image`, `audio`, `video`, and `generic` — displayed as **Other files** in the UI), with independent per-media-type ingestion, preview, and transcoding rules alongside housekeeping schedules and custom metadata fields.

---

## ➕ Creating a Database

1. Click **Create Database** on the Databases dashboard.
2. Configure the database parameters:

### 1. General Configuration
* **Name**: Display label for the database (1–64 characters, alphanumeric and underscores starting with a letter or underscore).
* **Max Queued Entries (`n_max_queued`)**: Maximum number of entries queued for background processing when all FFmpeg worker slots are busy (`0` disables queueing).

### 2. Media Types & Processing *(Updated in v4.0)*
Configure each media type independently. By default, all four media types are allowed and automatic WebP preview generation is enabled for convertible types (`image`, `audio`, `video`):

* **Image (`image`)**, **Audio (`audio`)**, and **Video (`video`)**:
  * **Allowed**: Enable or disable new uploads and imports for this media type. Disabling a type does **not** modify, hide, or delete existing entries.
  * **Create Preview**: Generate WebP thumbnails (`.webp`) automatically on entry ingestion.
  * **Auto Conversion**:
    * Images: `image/avif`, `image/jpeg`, `image/webp`, or none (original).
    * Audio: `audio/flac`, `audio/opus`, or none (original).
    * Video: `video/mp4`, `video/webm`, or none (original).
* **Other files (`generic`)**:
  * **Allowed**: Enable or disable non-media / unstructured files (e.g., PDFs, ZIP archives, SVGs, arbitrary binaries). Automatic preview generation and transcoding do not apply to `generic` entries (custom WebP previews can still be uploaded via API).

> **Strict Disjoint Classification:** Supported image, audio, and video MIME types always classify into `image`, `audio`, or `video` — even if that type is disabled. Disabling `image` while keeping `Other files` (`generic`) enabled rejects image uploads with `415 Unsupported Media Type` rather than storing them as `generic`.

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

> **Note:** Custom field names cannot collide (case-insensitively) with reserved standard or media field names (`id`, `status`, `timestamp`, `filename`, `filesize`, `mime_type`, `media_type`, `width`, `height`, `duration`, `channels`, `created_at`, `updated_at`, `preview_filesize`).

---

## ⚙️ Database Settings Overview *(Updated in v4.0)*

The **Database Settings** page keeps **Statistics** (`Entry Count`, `Total Disk Space`) pinned at the top and groups all configuration panels into collapsible sections so large schemas stay easy to navigate:

* **General & Media Configuration** *(expanded by default)*: Database name, queue limit (`n_max_queued`), per-media-type **Media Types & Processing** rules (`Image`, `Audio`, `Video`, `Other files`), and housekeeping rules.
* **Custom Metadata Fields**: Add, rename, index, or remove custom metadata columns.
* **Webhooks** *(Admin / `can_admin`)*: Configure outbound event notifications and `FilterGroup` predicates in a dedicated modal.
* **Sync Targets (Edge → Central)** *(Admin / `can_admin`)*: Configure upstream replication rules, inspect outbound queue state and scan cursor, and rewind or retry backfills.
* **Data Management** *(Upload / `can_create`)*: Import ZIP archives into the database.
* **Danger Zone** *(Global Admin)*: Permanently delete the database.

For step-by-step instructions on configuring webhooks and Edge → Central sync targets, see [Webhooks & Edge Sync](./07-webhooks-and-sync.md).
