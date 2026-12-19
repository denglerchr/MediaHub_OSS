---
sidebar_position: 3
title: Uploading Media Entries
---

# Uploading Media Entries

Entries can be uploaded via the Angular Web UI or programmatically via HTTP REST endpoints. Each upload is classified into a canonical `media_type` (`image`, `audio`, `video`, or `generic`) from its normalized MIME type — falling back to the filename extension when `Content-Type` is omitted or `application/octet-stream` — validated against `config.<media_type>.allowed` (`415 Unsupported Media Type` if disallowed), and processed using that media type's `create_preview` and `auto_conversion` settings.

---

## 💻 Uploading via Web UI

1. Open a database from the main dashboard.
2. Click **Upload Entry** or **Bulk Upload**.
3. Select media files from your machine.
4. Fill in custom metadata values defined for the target database.
5. Click **Submit Upload**.

---

## 📍 Automatic Metadata Extraction *(New in v3.2)*

When files are selected in the upload dialog, MediaHub inspects them locally in the browser and pre-fills the form:

* **Capture timestamp**: extracted from JPEG EXIF data and from MP4 movies (`creation_time`).
* **GPS location**: extracted from JPEG EXIF GPS tags and written into every `COORDINATE` custom field of the database.
* **Bulk uploads**: extraction runs **per file** — each file in a multi-file upload gets its own timestamp and coordinates. Files without embedded metadata fall back to the values entered in the form (timestamp defaults to the current time).
* The extracted values are only pre-filled: they remain visible and editable in the form before submitting, so you can override or clear them.

> **Note:** Extraction happens entirely client-side; no metadata is sent to external services.

---

## ⚡ Synchronous vs. Asynchronous Upload Threshold

MediaHub optimizes memory and disk utilization during uploads using the `max_sync_upload_size` configuration setting (default `4MB`):

* **Synchronous Processing (File Size ≤ `max_sync_upload_size`)**:
  * Buffered in RAM for fast ingestion; transcoding and storing the entry file occur synchronously before returning `201 Created`.
  * If `create_preview` is enabled (and no custom `preview` part was supplied), automatic preview generation runs asynchronously in the background, returning the entry with `status: "processing"` until the preview finishes.
* **Asynchronous Processing (File Size > `max_sync_upload_size`)**:
  * Streamed to temporary disk storage.
  * Transcoding runs in a background worker pool (`n_max_queued` configuration).
  * Returns an HTTP `202 Accepted` response immediately while processing completes asynchronously.

---

## 📤 Programmatic API Upload Example

Upload a file with custom metadata using `curl`:

```bash
curl -X POST "http://localhost:8080/api/database/01HGFB9Z5W7ABCDEFGHJKMNPQR/entry" \
  -H "Authorization: Bearer srv_your_api_key_here" \
  -F "file=@/path/to/camera_capture.jpg" \
  -F 'metadata={"timestamp": 1780713653123, "filename": "camera_capture.jpg", "custom_fields": {"location": {"latitude": 49.6116, "longitude": 6.1319}, "defect_detected": false}}'
```

You can also attach an optional custom WebP preview (static or animated, max 128 KiB, max 200 × 200 px) to skip automatic preview generation:

```bash
  -F "preview=@/path/to/preview.webp;type=image/webp"
```

> **Note:** Custom field values must be nested under `custom_fields` — any other keys in the `metadata` JSON are ignored. `COORDINATE` values are objects (`{"latitude": …, "longitude": …}`).
