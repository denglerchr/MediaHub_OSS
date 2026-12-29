import { Entry, EntryStatus, MediaType, SearchFilter, SearchRequest } from '../../../core/models';
import { FullscreenSettings } from '../fullscreen-settings-modal/fullscreen-settings-modal.component';
import { isEntryReady, isPlayableMediaType, resolveEntryMediaType } from '../../../shared/utils/entry-domain';
import { isMimeTypeStreamable } from '../../../shared/utils/mime-types';

export function buildFullscreenSearchRequest(
  settings: Pick<FullscreenSettings, 'entryLimit' | 'activeSort'>,
  activeFilter?: SearchFilter,
): SearchRequest {
  const baseConditions = [
    { field: 'status', operator: '=', value: EntryStatus.Ready },
    { field: 'media_type', operator: '!=', value: MediaType.Generic },
  ];
  const filterClause: SearchFilter = activeFilter
    ? { operator: 'and', conditions: baseConditions, groups: [activeFilter] }
    : { operator: 'and', conditions: baseConditions };
  return {
    filter: filterClause,
    pagination: { limit: settings.entryLimit, offset: 0 },
    sort: settings.activeSort ?? { field: 'timestamp', direction: 'desc' },
  };
}

export function isPlayableReadyEntry(entry: Entry): boolean {
  if (!isEntryReady(entry)) {
    return false;
  }
  const mt = resolveEntryMediaType(entry);
  return (
    isPlayableMediaType(mt) &&
    (mt === MediaType.Image || isMimeTypeStreamable(entry.mime_type || ''))
  );
}

export function shuffleInPlace<T>(array: T[]): void {
  for (let i = array.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1));
    [array[i], array[j]] = [array[j], array[i]];
  }
}

export interface PruneResult {
  changed: boolean;
  playlist: Entry[];
  knownEntryIds: Set<number>;
  currentIndex: number;
  currentRemoved: boolean;
}

/**
 * Drops playlist items that vanished from the fetched window or are no longer ready.
 * Only preserves items older than the window floor when sorting by `timestamp desc`.
 */
export function pruneFullscreenPlaylist(
  playlist: readonly Entry[],
  fetchedEntries: readonly Entry[],
  currentEntryId: number | null,
  currentIndex: number,
  activeSort?: FullscreenSettings['activeSort'],
): PruneResult {
  if (playlist.length === 0) {
    return {
      changed: false,
      playlist: [],
      knownEntryIds: new Set<number>(),
      currentIndex,
      currentRemoved: false,
    };
  }
  if (fetchedEntries.length === 0) {
    return {
      changed: true,
      playlist: [],
      knownEntryIds: new Set<number>(),
      currentIndex: -1,
      currentRemoved: currentEntryId !== null,
    };
  }

  const isTimestampDesc =
    !activeSort || (activeSort.field === 'timestamp' && activeSort.direction !== 'asc');
  const fetchedById = new Map(fetchedEntries.map((e) => [e.id, e] as const));
  const windowFloor = fetchedEntries.reduce(
    (min, e) => Math.min(min, e.timestamp || 0),
    Number.MAX_SAFE_INTEGER,
  );

  const kept = playlist.filter((item) => {
    const fetched = fetchedById.get(item.id);
    if (fetched) {
      return isPlayableReadyEntry(fetched);
    }
    return isTimestampDesc && (item.timestamp || 0) < windowFloor;
  });

  if (kept.length === playlist.length) {
    return {
      changed: false,
      playlist: [...playlist],
      knownEntryIds: new Set(kept.map((e) => e.id)),
      currentIndex,
      currentRemoved: false,
    };
  }

  const knownEntryIds = new Set(kept.map((e) => e.id));
  if (kept.length === 0) {
    return {
      changed: true,
      playlist: [],
      knownEntryIds,
      currentIndex: -1,
      currentRemoved: currentEntryId !== null,
    };
  }

  if (currentEntryId !== null) {
    const idx = kept.findIndex((e) => e.id === currentEntryId);
    if (idx !== -1) {
      return { changed: true, playlist: kept, knownEntryIds, currentIndex: idx, currentRemoved: false };
    }
    return { changed: true, playlist: kept, knownEntryIds, currentIndex, currentRemoved: true };
  }

  return {
    changed: true,
    playlist: kept,
    knownEntryIds,
    currentIndex: Math.min(currentIndex, kept.length - 1),
    currentRemoved: false,
  };
}

export interface MergePlaylistResult {
  playlist: Entry[];
  knownEntryIds: Set<number>;
  currentIndex: number;
  addedAny: boolean;
  replacedForLimitOne: boolean;
}

/**
 * Merges newly fetched ready entries into the live playlist without interrupting
 * the currently playing entry, enforcing bounded `entryLimit` and tail-only shuffle.
 */
export function mergeFetchedPlaylistEntries(
  playlist: readonly Entry[],
  readyEntries: readonly Entry[],
  knownEntryIds: ReadonlySet<number>,
  currentEntryId: number | null,
  currentIndex: number,
  settings: Pick<FullscreenSettings, 'entryLimit' | 'shuffle'>,
): MergePlaylistResult {
  const newEntries = readyEntries.filter((e) => !knownEntryIds.has(e.id));
  if (newEntries.length === 0) {
    return {
      playlist: [...playlist],
      knownEntryIds: new Set(knownEntryIds),
      currentIndex,
      addedAny: false,
      replacedForLimitOne: false,
    };
  }

  if (settings.entryLimit === 1) {
    const newest = newEntries[0];
    return {
      playlist: [newest],
      knownEntryIds: new Set([newest.id]),
      currentIndex: 0,
      addedAny: true,
      replacedForLimitOne: true,
    };
  }

  let nextPlaylist = [...playlist, ...newEntries];
  if (nextPlaylist.length > settings.entryLimit) {
    const latestIds = new Set(readyEntries.map((e) => e.id));
    let excess = nextPlaylist.length - settings.entryLimit;
    nextPlaylist = nextPlaylist.filter((item) => {
      if (excess > 0 && item.id !== currentEntryId && !latestIds.has(item.id)) {
        excess--;
        return false;
      }
      return true;
    });
    if (excess > 0) {
      nextPlaylist = nextPlaylist.filter((item) => {
        if (excess > 0 && item.id !== currentEntryId) {
          excess--;
          return false;
        }
        return true;
      });
    }
  }

  const nextKnown = new Set(nextPlaylist.map((e) => e.id));
  const resolvedIdx =
    currentEntryId !== null ? nextPlaylist.findIndex((e) => e.id === currentEntryId) : currentIndex;
  const nextIndex = resolvedIdx !== -1 ? resolvedIdx : currentIndex;

  if (settings.shuffle) {
    const played = nextPlaylist.slice(0, nextIndex + 1);
    const pending = nextPlaylist.slice(nextIndex + 1);
    shuffleInPlace(pending);
    nextPlaylist = [...played, ...pending];
  }

  return {
    playlist: nextPlaylist,
    knownEntryIds: nextKnown,
    currentIndex: nextIndex,
    addedAny: true,
    replacedForLimitOne: false,
  };
}
