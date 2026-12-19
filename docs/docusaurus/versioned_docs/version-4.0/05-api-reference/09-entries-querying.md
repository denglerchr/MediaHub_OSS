---
sidebar_position: 9
title: Entries Querying & Bulk Operations
---

# Entries Querying & Bulk Operations

Endpoints for querying, structured searching, exporting, importing, and bulk deleting media entries.

---

## `GET /api/database/{database_id}/entries`

Queries a database for a paginated list of entry metadata with time-range filtering and sorting.

* **Role Required**: `can_view` on database
* **Path Parameters**:
  * `database_id` (string, required): Database ULID.
* **Query Parameters**:
  * `limit` (integer, optional): Pagination limit (default `30`, maximum `1000`; values above `1000` return `400 Bad Request`).
  * `offset` (integer, optional): Pagination offset.
  * `order` (string, optional): Sort direction (`asc` or `desc`, default `desc`).
  * `sort_by` (string, optional): Field to sort by (`id`, `timestamp`, `created_at`, `updated_at`, default `timestamp`).
  * `time_field` (string, optional): Field to filter with `tstart`/`tend` (`timestamp`, `created_at`, `updated_at`, default `timestamp`).
  * `tstart` (integer, optional): Start timestamp in Unix milliseconds.
  * `tend` (integer, optional): End timestamp in Unix milliseconds.
  * `idstart` (integer, optional): Inclusive minimum entry ID (`> 0`).
  * `idend` (integer, optional): Inclusive maximum entry ID (`> 0`, must satisfy `idstart <= idend` when both are provided).
  * `media_type` (string, optional, *New in v4.0*): Filter by one or more comma-separated media types (e.g., `media_type=img` or `media_type=img,video`), matched case-insensitively. Unrecognized values return `400 Bad Request`.
    | Canonical Value | Accepted Aliases |
    | :--- | :--- |
    | `image` | `image`, `img`, `images` |
    | `audio` | `audio`, `aud` |
    | `video` | `video`, `vid`, `videos` |
    | `generic` | `generic`, `gen`, `other`, `file`, `files`, `bin`, `binary` |
* **Response (`200 OK`)**:
  ```json
  [
    {
      "database_id": "01HGFB9Z5W7ABCDEFGHJKMNPQR",
      "id": 10232,
      "timestamp": 1790000000000,
      "created_at": 1790000500000,
      "updated_at": 1790001000000,
      "filesize": 8945000,
      "preview_filesize": 800,
      "media_type": "audio",
      "mime_type": "audio/flac",
      "filename": "a_new_name.flac",
      "status": "ready",
      "media_fields": {
        "duration": 150.2,
        "channels": 2
      },
      "custom_fields": {
        "artist": "A new artist",
        "album": "Demo Album"
      }
    }
  ]
  ```

---

## `POST /api/database/{database_id}/entries/search`

Executes structured, multi-condition search queries across native and custom metadata fields.

* **Role Required**: `can_view` on database
* **Path Parameters**:
  * `database_id` (string, required): Database ULID.
* **Operators & Available Fields**:
  * Scalar fields (`TEXT`, `INTEGER`, `REAL`, `BOOLEAN`): `=`, `!=`, `>`, `<`, `>=`, `<=`, `LIKE`.
  * Standard `media_type` field *(New in v4.0)*: supports `=` and `!=` with the same case-insensitive alias table as `GET .../entries` (plus integer codes `1..4`). Invalid operators or values return `400 Bad Request`.
  * Unified media fields (`width`, `height`, `duration`, `channels`) are available on every database regardless of configuration; rows with `NULL` for inapplicable media fields do not match scalar predicates on those columns.
  * `COORDINATE` fields *(New in v3.2)*: only the spatial operator `in_box`, whose `value` is a bounding box:
    ```json
    {
      "field": "location",
      "operator": "in_box",
      "value": { "min_lat": 48.0, "max_lat": 48.3, "min_lng": 11.3, "max_lng": 11.7 }
    }
    ```
    A bounding box crossing the antimeridian (`min_lng > max_lng`) is automatically split into two query regions.
* **Sorting**: `sort.field` must be a scalar field. Sorting by a `COORDINATE` field returns `400 Bad Request` (2D coordinates have no natural ordering). `pagination.limit` is required and must be between `1` and `1000`.
* **Request Body**:
  ```json
  {
    "filter": {
      "operator": "and",
      "conditions": [
        { "field": "media_type", "operator": "=", "value": "audio" },
        { "field": "duration", "operator": ">", "value": 60.0 },
        { "field": "artist", "operator": "=", "value": "Demo" },
        {
          "field": "location",
          "operator": "in_box",
          "value": { "min_lat": 48.0, "max_lat": 48.3, "min_lng": 11.3, "max_lng": 11.7 }
        }
      ]
    },
    "sort": {
      "field": "timestamp",
      "direction": "desc"
    },
    "pagination": {
      "offset": 0,
      "limit": 30
    }
  }
  ```
* **Response (`200 OK`)**: Returns array of matching entry metadata objects (empty array if nothing matches).
* **Error Responses**: `400 Bad Request` for unknown/whitelisted-invalid fields, using `in_box` on a non-`COORDINATE` field, using a scalar operator on a `COORDINATE` field, sorting by a `COORDINATE` field, or a missing `pagination.limit`.

---

## `POST /api/database/{database_id}/entries/export`

Streams a ZIP archive containing media files and an `entries.csv` metadata sheet for a specified set of entry IDs.

* **Role Required**: `can_view` on database
* **Path Parameters**:
  * `database_id` (string, required): Database ULID.
* **Request Body**:
  ```json
  {
    "ids": [10232, 10233, 10234, 10500]
  }
  ```
* **Response (`200 OK`)**: Binary stream with `Content-Type: application/zip` and `Content-Disposition: attachment; filename="{database_id}_export.zip"`.
* **CSV Columns**: `entries.csv` uses a unified header across all databases:
  `id, filename, timestamp, filesize, previewsize, mime_type, media_type, status, width, height, duration, channels, <custom_fields...>`
  `COORDINATE` fields are serialized as `"<latitude>, <longitude>"` (e.g. `48.137154, 11.576124`).

---

## `POST /api/database/{database_id}/entries/import`

Bulk-imports media files and metadata from an uploaded ZIP archive containing `entries.csv`.

* **Role Required**: `can_create` on database
* **Path Parameters**:
  * `database_id` (string, required): Database ULID.
* **Form Data Parts**:
  * `file` (required): Uploaded ZIP archive.
  * `config` (optional JSON string): Import options (`mode`: `"generate_new"` or `"skip"`, `custom_field_mapping`, `unmapped_fields`: `"ignore"` or `"fail"`).
* **Compatibility & Validation**:
  * Accepts the unified v4.0 CSV header as well as legacy v3.4 archives without a `media_type` column (in which case `media_type` is inferred from `mime_type`).
  * `media_type`, `width`, `height`, `duration`, and `channels` are automatically excluded from custom field mapping.
  * Each row is checked against `config.<media_type>.allowed`; disallowed media types are skipped/reported per row rather than rejecting the entire archive upfront.
* **Response (`202 Accepted`)**:
  ```json
  {
    "database_id": "01HGFB9Z5W7ABCDEFGHJKMNPQR",
    "message": "Import job started successfully. The archive is being processed in the background."
  }
  ```

---

## `POST /api/database/{database_id}/entries/delete`

Deletes multiple entries in a single atomic database operation.

* **Role Required**: `can_delete` on database
* **Path Parameters**:
  * `database_id` (string, required): Database ULID.
* **Request Body**:
  ```json
  {
    "ids": [10232, 10233, 10234, 10500]
  }
  ```
* **Response (`200 OK`)**:
  ```json
  {
    "database_id": "01HGFB9Z5W7ABCDEFGHJKMNPQR",
    "deleted_count": 4,
    "space_freed_bytes": 15000000,
    "message": "Successfully deleted 4 entries.",
    "errors": ""
  }
  ```
