---
sidebar_position: 1
title: Overview & Features
slug: /
---

# Overview & Features

**MediaHub** is an open-source media asset management server and REST API for storing and retrieving images, audio, video, and generic files with custom metadata. 

Built with a **Go** backend and an embedded **Angular** web interface, MediaHub provides single-binary deployments with low memory usage, suitable for both edge device collection and enterprise server infrastructure.

---

## 🎯 Primary Use Cases

MediaHub is specifically designed for **data acquisition pipelines** and **edge media storage**:

* **Camera & Machine Vision Pipelines**: Storing image or video streams in production environments (e.g., quality control, defect detection, wildlife observation).
* **Audio Condition Monitoring**: Ingesting audio samples captured via microphones for industrial machine monitoring or environmental acoustics.
* **Edge Storage with Auto-Purging**: Operating on disk-constrained edge hardware with strict retention rules.
* **Edge-to-Central Pipelines**: Collecting and filtering media on distributed edge nodes before replicating selected entries upstream to a central server.
* **ML & AI Ingestion Pipelines**: Attaching custom metadata (e.g., model predictions, bounding boxes, sensor metrics) to stored media entries, triggering downstream webhooks, and querying via indexed fields.

Of course it can also be used to store media in other contexts, but in that case, other solutions might fit better.

---

## ✨ Key Features

* **Database & Storage Flexibility**:
  * **Database Drivers**: Built-in support for **SQLite** (single file / edge) and **PostgreSQL** (production scaling).
  * **Storage Drivers**: Local filesystem storage or **S3-compatible object storage** (AWS S3, MinIO, Wasabi, Ceph).
* **Unified Multi-Media Databases** *(New in v4.0)*:
  * Databases are no longer locked to a single media type. Every database can ingest, store, preview, transcode, search, export, and sync any combination of `image`, `audio`, `video`, and `generic` files (*Other files* in the UI).
  * Configure independent per-media-type policies (`allowed`, `create_preview`, and `auto_conversion` for `image`/`audio`/`video`; `allowed` for `generic`), with each entry storing its own `media_type`.
  * Filter entries by `media_type` (with convenient aliases such as `img`, `audio`, `video`, `generic`/`file`) across listing, search, webhook, and sync queries.
* **Dynamic Metadata & Custom Fields**:
  * Define custom typed metadata schemas (e.g., `confidence_score` [REAL], `is_defective` [BOOLEAN], `location` [COORDINATE] for GPS positions) per database.
  * Standard fields (including `media_type`), all unified media fields (`width`, `height`, `duration`, `channels`), and custom fields are indexed directly for fast range, comparison, and wildcard text searches (`>`, `<`, `>=`, `<=`, `!=`, `LIKE`), plus bounding-box (`in_box`) spatial searches on `COORDINATE` fields.
  * Automatic client-side extraction of capture timestamps and GPS coordinates (JPEG EXIF / MP4) during upload, pre-filling `COORDINATE` fields.
* **Automated Housekeeping**:
  * Background worker periodically enforces retention rules.
  * Configure cleanup based on **maximum entry age** (e.g., 30 days, or `0` to disable) and **disk space limits** (e.g., 100GB, or `0` to disable).
* **Automated Media Transcoding**:
  * Automatic FFmpeg-powered media conversion on ingestion configured independently per media type (e.g., images to `JPEG`/`WebP`/`AVIF`, audio to `FLAC`/`Opus`, video to `WebM`/`MP4`).
  * On-the-fly format conversion (`image` and `audio` entries) and dynamic image resizing (`width`, `height`, `fit`) upon download without modifying the stored original.
  * Automated per-media-type WebP preview generation for UI thumbnail viewing, plus custom WebP preview upload and management endpoints (`POST`/`PUT`/`DELETE .../preview` or optional `preview` multipart upload) across all entry media types.
* **Hybrid Authentication & RBAC**:
  * Support for **OpenID Connect (OIDC / SSO)** (e.g., Keycloak, Authentik, Okta) with automatic user provisioning.
  * Local **Basic Auth**, **JWT Access/Refresh tokens**, and long-lived **API Keys** with scope restrictions.
  * Fine-grained Role-Based Access Control (RBAC) per database (`can_view`, `can_create`, `can_edit`, `can_delete`, `can_admin`).
  * Dedicated administrator break-glass bypass (`/login?local=1`) when OIDC-only mode is enforced.
* **Single Binary Deployment**:
  * The Angular web UI is compiled and embedded into the Go executable for zero-dependency execution.
* **Event-Driven Webhooks** *(New in v3.4)*:
  * Configure per-database outbound HTTP `POST` webhooks for `entry.ready`, `entry.updated`, and `entry.failed` lifecycle events.
  * Filter notifications with reusable `FilterGroup` predicates, Standard Webhooks headers (`webhook-id`, `webhook-timestamp`), optional custom headers, configurable `allowed_hosts` host policies, and non-blocking in-memory worker dispatch.
* **One-Way Edge → Central Synchronization** *(New in v3.4)*:
  * Replicate matching ready entries (metadata, streamed file binary, and WebP preview) from edge MediaHub nodes to central archives in FIFO order (`create-only`, never deletes on Central).
  * Supports `Idempotency-Key` upload deduplication (`POST /api/database/{database_id}/entry`), `static_fields` edge attribution, automatic cursor-based chunked backfills and catch-up, and connection/schema validation.
* **Bulk Export & Import**:
  * Export and import databases and media entries via compressed ZIP archives.

---

## 🔍 Decision Guide: MediaHub vs. Immich / PhotoPrism

If you are deciding which self-hosted media platform to choose, consider the core focus of each project:

| Feature / Goal | **MediaHub** | **Immich / PhotoPrism / LibrePhotos** |
| :--- | :--- | :--- |
| **Primary Audience** | Industrial pipelines, edge devices, ML/AI engineers, developers | Personal photo backup, families, privacy-conscious consumers |
| **Use-Case Target** | 24/7 automated media acquisition, machine telemetry, sensor storage | Cloud photo alternative (Google Photos / Apple Photos replacement) |
| **Data Retention / Cleanup**| **Built-in automated housekeeping** by age & disk usage | Intended for permanent personal photo archiving |
| **Metadata Management** | **Custom indexed schema fields** per database (e.g. model confidence) | Fixed EXIF, facial recognition, geocoding, album tagging |
| **API & Service Accounts** | First-class API keys with granular scopes (`scope_create`, `scope_view`) | User-centric web authentication and mobile app sync |
| **Transcoding Goal** | Space reduction & edge optimization (e.g., WebP/FLAC conversion) | High-fidelity photo preservation and HLS video streaming |

> **Summary**: If you need to back up your personal smartphone photo album, tools like **Immich** or **PhotoPrism** are ideal. If you are building an automated camera system, IoT acoustic monitor, or ML pipeline that ingests media 24/7 with strict storage quotas and custom metadata, **MediaHub** is designed for your workflow.
