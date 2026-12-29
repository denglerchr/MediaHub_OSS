import { Injectable } from '@angular/core';
import {
  CustomField,
  FullscreenMode,
  FullscreenOverlayVisibility,
  FullscreenSource,
} from '../models';

export type EntryViewMode = 'grid' | 'list' | 'map';

export interface PersistedFullscreenPrefs {
  mode: FullscreenMode;
  source: FullscreenSource;
  delaySeconds: number;
  entryLimit: number;
  shuffle: boolean;
  repeat: boolean;
  overlayVisibility: FullscreenOverlayVisibility;
  overlayFields: string[];
}

export interface UserPreferences {
  version: 1;
  viewMode: EntryViewMode;
  imagesPerPage: number;
  fullscreenByDb: Record<string, PersistedFullscreenPrefs>;
}

const STORAGE_KEY = 'mediahub_prefs_v1';

export const DEFAULT_FULLSCREEN_PREFS: Readonly<PersistedFullscreenPrefs> = {
  mode: 'slideshow',
  source: 'live',
  delaySeconds: 20,
  entryLimit: 50,
  shuffle: false,
  repeat: true,
  overlayVisibility: 'always',
  overlayFields: [],
};

const VALID_VIEW_MODES: readonly EntryViewMode[] = ['grid', 'list', 'map'];
const VALID_MODES: readonly FullscreenMode[] = ['slideshow', 'manual'];
const VALID_SOURCES: readonly FullscreenSource[] = ['filtered', 'live'];
const VALID_OVERLAY_VISIBILITY: readonly FullscreenOverlayVisibility[] = ['always', 'hud', 'off'];

function clampInt(value: unknown, min: number, max: number, fallback: number): number {
  if (typeof value !== 'number' || !Number.isFinite(value)) {
    return fallback;
  }
  return Math.min(Math.max(Math.trunc(value), min), max);
}

function sanitizeFullscreenPrefs(raw: unknown): PersistedFullscreenPrefs {
  const obj = raw && typeof raw === 'object' ? (raw as Record<string, unknown>) : {};
  const mode = VALID_MODES.includes(obj['mode'] as FullscreenMode)
    ? (obj['mode'] as FullscreenMode)
    : DEFAULT_FULLSCREEN_PREFS.mode;
  const source = VALID_SOURCES.includes(obj['source'] as FullscreenSource)
    ? (obj['source'] as FullscreenSource)
    : DEFAULT_FULLSCREEN_PREFS.source;
  const overlayVisibility = VALID_OVERLAY_VISIBILITY.includes(
    obj['overlayVisibility'] as FullscreenOverlayVisibility,
  )
    ? (obj['overlayVisibility'] as FullscreenOverlayVisibility)
    : DEFAULT_FULLSCREEN_PREFS.overlayVisibility;
  const overlayFields = Array.isArray(obj['overlayFields'])
    ? obj['overlayFields'].filter((f): f is string => typeof f === 'string' && f.length > 0)
    : [];

  return {
    mode,
    source,
    delaySeconds: clampInt(obj['delaySeconds'], 1, 86400, DEFAULT_FULLSCREEN_PREFS.delaySeconds),
    entryLimit: clampInt(obj['entryLimit'], 1, 1000, DEFAULT_FULLSCREEN_PREFS.entryLimit),
    shuffle: typeof obj['shuffle'] === 'boolean' ? obj['shuffle'] : DEFAULT_FULLSCREEN_PREFS.shuffle,
    repeat: typeof obj['repeat'] === 'boolean' ? obj['repeat'] : DEFAULT_FULLSCREEN_PREFS.repeat,
    overlayVisibility,
    overlayFields,
  };
}

const DEFAULT_IMAGES_PER_PAGE = 200;

function sanitizeImagesPerPage(value: unknown): number {
  return clampInt(value, 1, 999, DEFAULT_IMAGES_PER_PAGE);
}

function defaultPrefs(): UserPreferences {
  return {
    version: 1,
    viewMode: 'grid',
    imagesPerPage: DEFAULT_IMAGES_PER_PAGE,
    fullscreenByDb: {},
  };
}

@Injectable({ providedIn: 'root' })
export class UserPreferencesService {
  private prefs: UserPreferences;

  constructor() {
    this.prefs = this.loadFromStorage();
  }

  public getViewMode(): EntryViewMode {
    return this.prefs.viewMode;
  }

  public setViewMode(mode: EntryViewMode): void {
    if (!VALID_VIEW_MODES.includes(mode)) {
      return;
    }
    this.prefs = { ...this.prefs, viewMode: mode };
    this.saveToStorage();
  }

  public getImagesPerPage(): number {
    return this.prefs.imagesPerPage;
  }

  public setImagesPerPage(limit: number): void {
    this.prefs = { ...this.prefs, imagesPerPage: sanitizeImagesPerPage(limit) };
    this.saveToStorage();
  }

  public getFullscreenPrefs(
    dbId: string,
    customFields: readonly CustomField[] = [],
  ): PersistedFullscreenPrefs {
    const sanitized = sanitizeFullscreenPrefs(this.prefs.fullscreenByDb[dbId]);
    const validCustom = new Set(customFields.map((cf) => `custom:${cf.name}`));
    return {
      ...sanitized,
      overlayFields: sanitized.overlayFields.filter(
        (f) => !f.startsWith('custom:') || validCustom.has(f),
      ),
    };
  }

  public setFullscreenPrefs(dbId: string, prefs: PersistedFullscreenPrefs): void {
    if (!dbId) {
      return;
    }
    const sanitized = sanitizeFullscreenPrefs(prefs);
    this.prefs = {
      ...this.prefs,
      fullscreenByDb: {
        ...this.prefs.fullscreenByDb,
        [dbId]: sanitized,
      },
    };
    this.saveToStorage();
  }

  private loadFromStorage(): UserPreferences {
    try {
      const raw = localStorage.getItem(STORAGE_KEY);
      if (!raw) {
        return defaultPrefs();
      }
      const parsed = JSON.parse(raw) as Record<string, unknown> | null;
      if (!parsed || typeof parsed !== 'object') {
        return defaultPrefs();
      }
      const viewMode = VALID_VIEW_MODES.includes(parsed['viewMode'] as EntryViewMode)
        ? (parsed['viewMode'] as EntryViewMode)
        : 'grid';
      const imagesPerPage = sanitizeImagesPerPage(parsed['imagesPerPage']);
      const fullscreenByDb: Record<string, PersistedFullscreenPrefs> = {};
      if (parsed['fullscreenByDb'] && typeof parsed['fullscreenByDb'] === 'object') {
        for (const [dbId, value] of Object.entries(
          parsed['fullscreenByDb'] as Record<string, unknown>,
        )) {
          fullscreenByDb[dbId] = sanitizeFullscreenPrefs(value);
        }
      }
      return { version: 1, viewMode, imagesPerPage, fullscreenByDb };
    } catch {
      return defaultPrefs();
    }
  }

  private saveToStorage(): void {
    try {
      localStorage.setItem(STORAGE_KEY, JSON.stringify(this.prefs));
    } catch {
      // Storage unavailable (private browsing / quota exceeded) — stay in-memory.
    }
  }
}
