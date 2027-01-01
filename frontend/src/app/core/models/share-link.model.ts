import { Database } from './database.model';

export const SHARE_LINK_TOKEN_PATTERN = /^shr_[0-9a-f]{64}$/;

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

export type ShareLinkStatus = 'active' | 'expiring' | 'expired';

export interface ShareLinkStatusInfo {
  status: ShareLinkStatus;
  label: string;
}

const EXPIRING_SOON_MS = 7 * 24 * 60 * 60 * 1000;

export function getShareLinkStatus(expiresAt: number, now = Date.now()): ShareLinkStatusInfo {
  const remaining = expiresAt - now;
  if (remaining <= 0) {
    return { status: 'expired', label: 'Expired' };
  }
  if (remaining <= EXPIRING_SOON_MS) {
    return { status: 'expiring', label: 'Expiring soon' };
  }
  return { status: 'active', label: 'Active' };
}

export interface ShareLinkModalData {
  database: Database;
  shareLink?: DatabaseShareLink;
  mode?: ShareLinkModalMode;
}
