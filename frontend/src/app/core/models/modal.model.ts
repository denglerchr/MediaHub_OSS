// frontend/src/app/models/modal.model.ts

import { ApiKey } from './api-key.model';
import { Coordinate, Entry, SearchFilter, SearchSort } from './entry.model';
import { SyncEntriesModalData, SyncModalData, WebhookModalData } from './outbound.model';
import { ShareLinkModalData } from './share-link.model';
import { Observable } from 'rxjs';

export interface ConfirmationModalData {
  title?: string;
  message: string;
  confirmText?: string;
  cancelText?: string;
  confirmButtonClass?: string;
}

export interface ApiKeyModalData {
  userId: string;
  apiKey?: ApiKey;
}

export interface UploadEntryModalData {
  files?: File[];
}

export type FullscreenMode = 'slideshow' | 'manual';
export type FullscreenSource = 'filtered' | 'live';
export type FullscreenOverlayVisibility = 'always' | 'hud' | 'off';

export interface FullscreenSettings {
  mode: FullscreenMode;
  source: FullscreenSource;
  delaySeconds: number;
  entryLimit: number;
  shuffle: boolean;
  repeat: boolean;
  overlayVisibility: FullscreenOverlayVisibility;
  overlayFields: string[];
  // Runtime-only launch inputs (never persisted to localStorage)
  startEntryId?: number;
  activeFilter?: SearchFilter;
  activeSort?: SearchSort;
  initialEntries?: Entry[];
}

export interface EntryNavigationContext {
  dbId: string;
  entries: Entry[];
  currentPage: number;
  hasNextPage: boolean;
  requestPage?: (page: number) => Observable<Entry[]>;
  onEntryChanged?: (entry: Entry, page: number) => void;
  onLaunchFullscreen?: (entry: Entry) => void;
}

export interface EntryDetailModalData {
  navigation?: EntryNavigationContext;
}

export interface EntryMapModalData {
  dbId: string;
  entry: Entry;
  fieldName: string;
  coordinate: Coordinate;
  siblingEntries?: Entry[];
  onSelectEntry?: (entry: Entry) => void;
}

export interface ModalRegistry {
  confirmationModal: { data: ConfirmationModalData; result: boolean };
  apiKeyModal: { data: ApiKeyModalData; result: boolean };
  uploadEntryModal: { data: UploadEntryModalData | undefined; result: boolean };
  createDatabaseModal: { data: undefined; result: boolean };
  editEntryModal: { data: undefined; result: boolean };
  entryDetailModal: { data: EntryDetailModalData | undefined; result: void };
  entryMapModal: { data: EntryMapModalData; result: void };
  fullscreenSettingsModal: { data: undefined; result: FullscreenSettings };
  webhookModal: { data: WebhookModalData; result: boolean };
  syncModal: { data: SyncModalData; result: boolean };
  syncEntriesModal: { data: SyncEntriesModalData; result: boolean };
  shareLinkModal: { data: ShareLinkModalData; result: boolean };
}

export type ModalId = keyof ModalRegistry;
