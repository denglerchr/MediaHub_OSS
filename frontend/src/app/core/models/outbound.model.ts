import { Database } from './database.model';
import { SearchFilter } from './entry.model';

export type WebhookEventType = 'entry.ready' | 'entry.updated' | 'entry.failed';

export const WEBHOOK_EVENT_OPTIONS: ReadonlyArray<{
  value: WebhookEventType;
  label: string;
  description: string;
}> = [
  {
    value: 'entry.ready',
    label: 'entry.ready',
    description: 'Triggered when ingestion and media processing complete.',
  },
  {
    value: 'entry.updated',
    label: 'entry.updated',
    description: 'Triggered when metadata, custom fields, or custom previews change.',
  },
  {
    value: 'entry.failed',
    label: 'entry.failed',
    description: 'Triggered when asynchronous media processing fails.',
  },
];

export interface DatabaseWebhook {
  id: string;
  database_id: string;
  name: string;
  url: string;
  events: WebhookEventType[];
  headers: Record<string, string>;
  filter: SearchFilter | null;
  enabled: boolean;
  last_status_code: number;
  last_error: string;
  last_error_at: number | null;
  last_triggered_at: number;
  created_at: number;
  updated_at: number;
}

export interface WebhookCreatePayload {
  name: string;
  url: string;
  events?: WebhookEventType[];
  headers?: Record<string, string>;
  filter?: SearchFilter | null;
  enabled?: boolean;
}

export interface WebhookPatchPayload {
  name?: string;
  url?: string;
  events?: WebhookEventType[];
  headers?: Record<string, string>;
  filter?: SearchFilter | null;
  enabled?: boolean;
}

export interface WebhookTestResult {
  success: boolean;
  status_code: number;
  latency_ms: number;
  delivery_id: string;
  error: string;
}

export type SyncOutStatus = 'pending' | 'in_progress' | 'synced' | 'failed';

export interface DatabaseSync {
  id: string;
  database_id: string;
  name: string;
  remote_url: string;
  remote_database_id: string;
  api_key_hint: string;
  filter: SearchFilter | null;
  static_fields: Record<string, unknown>;
  enabled: boolean;
  sync_cursor_id: number;
  pending_count: number;
  in_progress_count: number;
  synced_count: number;
  failed_count: number;
  last_error: string;
  last_error_at: number | null;
  last_synced_at: number | null;
  created_at: number;
  updated_at: number;
}

export interface SyncCreatePayload {
  name: string;
  remote_url: string;
  remote_database_id: string;
  api_key: string;
  filter?: SearchFilter | null;
  static_fields?: Record<string, unknown>;
  enabled?: boolean;
  backfill?: boolean;
}

export interface SyncPatchPayload {
  name?: string;
  api_key?: string;
  filter?: SearchFilter | null;
  static_fields?: Record<string, unknown>;
  enabled?: boolean;
}

export interface SyncTestResult {
  success: boolean;
  latency_ms: number;
  remote_database_name: string;
  remote_version?: string;
  can_create: boolean;
  content_type_match: boolean;
  warnings: string[];
  error: string;
}

export interface SyncBackfillOptions {
  idstart?: number;
  retry_failed?: boolean;
}

export interface SyncBackfillResponse {
  sync_id: string;
  sync_cursor_id: number;
  retried_failed_count: number;
  message: string;
}

export interface SyncOutEntry {
  local_entry_id: number;
  remote_entry_id: number | null;
  remote_created_at: number | null;
  status: SyncOutStatus | string;
  attempts: number;
  next_retry_at: number | null;
  last_error: string;
}

export interface WebhookModalData {
  database: Database;
  webhook?: DatabaseWebhook;
}

export interface SyncModalData {
  database: Database;
  syncRule?: DatabaseSync;
}

export interface SyncEntriesModalData {
  database: Database;
  syncRule: DatabaseSync;
  syncEnabled: boolean;
}
