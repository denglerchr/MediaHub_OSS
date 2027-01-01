import { Database } from './database.model';

export const SHARE_LINK_TOKEN_PATTERN = /^shr_[0-9a-f]{64}$/;
const MAX_SHARE_LINK_LIFETIME_DAYS = 365;
export const MAX_SHARE_LINK_LIFETIME_MS = MAX_SHARE_LINK_LIFETIME_DAYS * 24 * 60 * 60 * 1000;

export interface DatabaseShareLink {
  id: string;
  database_id: string;
  name: string;
  token: string;
  created_at: number;
  expires_at: number;
  last_used_at: number | null;
}

export interface ShareLinkCreatePayload {
  name: string;
  expires_at: number;
}

export interface ShareLinkPatchPayload {
  name?: string;
  expires_at?: number;
}

export type ShareLinkModalMode = 'create' | 'edit' | 'view';

export interface ShareLinkModalData {
  database: Database;
  shareLink?: DatabaseShareLink;
  mode?: ShareLinkModalMode;
}
