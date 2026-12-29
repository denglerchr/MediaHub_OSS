import { Entry } from '../../../core/models';
import {
  mergeFetchedPlaylistEntries,
  pruneFullscreenPlaylist,
} from './fullscreen-playlist.utils';

describe('fullscreen-playlist.utils', () => {
  const img = (id: number, ts: number): Entry =>
    ({
      id,
      timestamp: ts,
      status: 'ready',
      media_type: 'image',
      mime_type: 'image/jpeg',
    }) as Entry;

  it('prunes deleted items in timestamp-desc window while keeping older items', () => {
    const playlist = [img(1, 300), img(2, 200), img(3, 100)];
    const fetched = [img(1, 300)]; // id 2 missing inside [200..300]? windowFloor=300 so id 2 kept!
    const keptOlder = pruneFullscreenPlaylist(playlist, fetched, 1, 0);
    expect(keptOlder.changed).toBeFalse();

    const fetchedWithFloor = [img(1, 300), img(4, 150)]; // id 2 (ts=200) is inside window -> dropped
    const pruned = pruneFullscreenPlaylist(playlist, fetchedWithFloor, 2, 1);
    expect(pruned.changed).toBeTrue();
    expect(pruned.currentRemoved).toBeTrue();
    expect(pruned.playlist.map((e) => e.id)).toEqual([1, 3]);
  });

  it('merges new entries while trimming exactly to entryLimit', () => {
    const playlist = [img(1, 10), img(2, 20), img(3, 30)];
    const known = new Set([1, 2, 3]);
    const ready = [img(4, 40), img(5, 50), img(3, 30)];
    const res = mergeFetchedPlaylistEntries(playlist, ready, known, 1, 0, {
      entryLimit: 3,
      shuffle: false,
    });
    expect(res.addedAny).toBeTrue();
    expect(res.playlist.length).toBe(3);
    expect(res.playlist.map((e) => e.id)).toContain(1); // active kept
  });
});
