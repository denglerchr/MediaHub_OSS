---
sidebar_position: 10
title: Audit Logging Endpoint
---

# Audit Logging Endpoint

Endpoint for querying system audit trail records tracking administrative and user actions across the platform.

---

## `GET /api/audit`

Retrieves a paginated list of system audit log entries.

* **Role Required**: `IsAdmin` (Global)
* **Query Parameters**:
  * `limit` (integer, optional): Number of audit records to return (default `30`, maximum `1000`).
  * `offset` (integer, optional): Pagination offset.
  * `order` (string, optional): Sort direction (`asc` or `desc`, default `desc`).
  * `tstart` (integer, optional): Start timestamp filter in milliseconds epoch.
  * `tend` (integer, optional): End timestamp filter in milliseconds epoch.

### Response (`200 OK`)

```json
[
  {
    "id": 1042,
    "timestamp": 1780713653123,
    "action": "entry.delete",
    "actor": "admin",
    "resource": "01HGFB9Z5W7ABCDEFGHJKMNPQR/entry/10232",
    "details": {
      "filesize_freed": 8945000,
      "filename": "my_song.wav"
    }
  },
  {
    "id": 1041,
    "timestamp": 1780713653123,
    "action": "auth.login",
    "actor": "editor_bob",
    "resource": "system",
    "details": {
      "method": "local",
      "ip_address": "192.168.1.50"
    }
  }
]
```

---

## 🕒 Log Lifecycle & Retention

When audit logs are stored in the database (`logging.audit.type = "database"`), retention is managed automatically:
* **`logging.audit.retention > 0`** (e.g. `31d`, `7d`): Scheduled housekeeping periodically purges audit records older than the configured duration.
* **`logging.audit.retention = 0`** (e.g. `"0"`, `"0d"`): Automated purging is disabled and all audit logs are retained indefinitely.

---

## 🔔 Webhook & Sync Audit Events *(New in v3.4)*

Administrative webhook and Edge → Central sync actions are also recorded in the audit log:
* **Webhooks**: `database.webhook_create`, `database.webhook_update`, `database.webhook_delete`, `database.webhook_test`
* **Sync Targets**: `database.sync_create`, `database.sync_update`, `database.sync_delete`, `database.sync_test`, `database.sync_backfill`

Sensitive credentials (custom webhook header values and Central `api_key` values) are **never** written into audit `details`.

