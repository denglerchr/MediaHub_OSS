import { createDefaultDatabaseConfig } from '../../core/models/database.model';
import { EntryStatus, MediaType } from '../../core/models/enums';
import {
  MEDIA_TYPE_OPTIONS,
  canDeleteEntry,
  canEditEntry,
  formatAllowedMediaTypes,
  formatEntryMediaType,
  formatMediaDuration,
  getGenericFileBadgeLabel,
  getPositiveMediaField,
  getVisibleMediaFields,
  isEntryBusy,
  isEntryDeleting,
  isEntryError,
  isEntryProcessing,
  isEntryQueued,
  isEntryReady,
  isPlayableMediaType,
  resolveEntryMediaType,
} from './entry-domain';

describe('entry-domain utilities', () => {
  describe('media fields, labels, and predicates', () => {
    it('computes visible media fields from allowed types and present entries', () => {
      const cfg = createDefaultDatabaseConfig({
        audio: { allowed: false },
        video: { allowed: false },
      });

      expect(getVisibleMediaFields(cfg, [])).toEqual(['width', 'height']);
      expect(
        getVisibleMediaFields(cfg, [
          { media_type: MediaType.Audio, media_fields: { duration: 12, channels: 2 } },
        ]),
      ).toEqual(['width', 'height', 'duration', 'channels']);
      expect(
        getVisibleMediaFields(
          createDefaultDatabaseConfig({
            image: { allowed: false },
            audio: { allowed: false },
            video: { allowed: false },
          }),
          [],
        ),
      ).toEqual([]);
      expect(
        getVisibleMediaFields(
          createDefaultDatabaseConfig({
            image: { allowed: false },
            audio: { allowed: false },
          }),
          [],
        ),
      ).toEqual(['width', 'height', 'duration']);
    });

    it('exposes canonical media type options and formats allowed types', () => {
      expect(MEDIA_TYPE_OPTIONS).toEqual([
        { value: MediaType.Image, label: 'Image' },
        { value: MediaType.Audio, label: 'Audio' },
        { value: MediaType.Video, label: 'Video' },
        { value: MediaType.Generic, label: 'Other files' },
      ]);
      expect(formatAllowedMediaTypes(null)).toBe('any');
      expect(
        formatAllowedMediaTypes(
          createDefaultDatabaseConfig({
            image: { allowed: false },
            audio: { allowed: false },
            video: { allowed: false },
            generic: { allowed: false },
          }),
        ),
      ).toBe('none (read-only)');
      expect(
        formatAllowedMediaTypes(
          createDefaultDatabaseConfig({
            audio: { allowed: false },
            video: { allowed: false },
          }),
        ),
      ).toBe('Image, Other files');
    });

    it('formats entry media type, checks playable types, and filters positive media fields', () => {
      expect(formatEntryMediaType({ media_type: MediaType.Generic })).toBe('Other files');
      expect(isPlayableMediaType(MediaType.Image)).toBeTrue();
      expect(isPlayableMediaType(MediaType.Audio)).toBeTrue();
      expect(isPlayableMediaType(MediaType.Video)).toBeTrue();
      expect(isPlayableMediaType(MediaType.Generic)).toBeFalse();

      expect(getPositiveMediaField({ media_fields: { width: 1200, duration: 0 } }, 'width')).toBe(
        1200,
      );
      expect(
        getPositiveMediaField({ media_fields: { width: 1200, duration: 0 } }, 'duration'),
      ).toBeNull();
      expect(getPositiveMediaField(null, 'channels')).toBeNull();
    });
  });

  describe('resolveEntryMediaType, formatMediaDuration, and getGenericFileBadgeLabel', () => {
    it('resolves explicit media_type or falls back cleanly to MIME classification', () => {
      expect(resolveEntryMediaType({ media_type: 'video', mime_type: 'application/pdf' })).toBe(
        MediaType.Video,
      );
      expect(resolveEntryMediaType({ mime_type: 'image/png' })).toBe(MediaType.Image);
      expect(resolveEntryMediaType({ mime_type: 'image/svg+xml' })).toBe(MediaType.Generic);
      expect(resolveEntryMediaType({ mime_type: 'audio/mpeg' })).toBe(MediaType.Audio);
      expect(resolveEntryMediaType({ mime_type: 'application/pdf' })).toBe(MediaType.Generic);
    });

    it('formats durations into M:SS (< 60 min) or H:MM:SS (>= 60 min) truncated to seconds', () => {
      expect(formatMediaDuration(undefined)).toBe('');
      expect(formatMediaDuration(null)).toBe('');
      expect(formatMediaDuration(0)).toBe('');
      expect(formatMediaDuration(5)).toBe('0:05');
      expect(formatMediaDuration(142.9)).toBe('2:22');
      expect(formatMediaDuration(3599.9)).toBe('59:59');
      expect(formatMediaDuration(7920)).toBe('2:12:00');
    });

    it('derives uppercase generic file labels from filename, MIME map, or fallback', () => {
      expect(getGenericFileBadgeLabel({ filename: 'archive.zip', mime_type: '' })).toBe('ZIP');
      expect(getGenericFileBadgeLabel({ filename: 'report.pdf', mime_type: 'application/pdf' })).toBe(
        'PDF',
      );
      expect(getGenericFileBadgeLabel({ filename: '', mime_type: 'application/pdf' })).toBe('PDF');
      expect(
        getGenericFileBadgeLabel({ filename: 'noext', mime_type: 'application/octet-stream' }),
      ).toBe('FILE');
    });
  });

  describe('entry status predicates and action guards', () => {
    it('identifies each EntryStatus accurately', () => {
      expect(isEntryProcessing({ status: EntryStatus.Processing })).toBeTrue();
      expect(isEntryProcessing({ status: EntryStatus.Ready })).toBeFalse();

      expect(isEntryQueued({ status: EntryStatus.Queued })).toBeTrue();
      expect(isEntryReady({ status: EntryStatus.Ready })).toBeTrue();
      expect(isEntryError({ status: EntryStatus.Error })).toBeTrue();
      expect(isEntryDeleting({ status: EntryStatus.Deleting })).toBeTrue();

      expect(isEntryBusy({ status: EntryStatus.Processing })).toBeTrue();
      expect(isEntryBusy({ status: EntryStatus.Queued })).toBeTrue();
      expect(isEntryBusy({ status: EntryStatus.Ready })).toBeFalse();
      expect(isEntryBusy({ status: EntryStatus.Error })).toBeFalse();
      expect(isEntryBusy({ status: EntryStatus.Deleting })).toBeFalse();
      expect(isEntryBusy(null)).toBeFalse();
      expect(isEntryBusy(undefined)).toBeFalse();
    });

    it('enforces canEditEntry and canDeleteEntry guards consistently', () => {
      expect(canEditEntry(null)).toBeFalse();
      expect(canDeleteEntry(undefined)).toBeFalse();

      expect(canEditEntry({ status: EntryStatus.Ready })).toBeTrue();
      expect(canDeleteEntry({ status: EntryStatus.Ready })).toBeTrue();

      expect(canEditEntry({ status: EntryStatus.Error })).toBeTrue();
      expect(canDeleteEntry({ status: EntryStatus.Error })).toBeTrue();

      // Queued entries can still have metadata edited, but cannot be deleted
      expect(canEditEntry({ status: EntryStatus.Queued })).toBeTrue();
      expect(canDeleteEntry({ status: EntryStatus.Queued })).toBeFalse();

      // Processing and deleting entries cannot be edited or deleted
      expect(canEditEntry({ status: EntryStatus.Processing })).toBeFalse();
      expect(canDeleteEntry({ status: EntryStatus.Processing })).toBeFalse();

      expect(canEditEntry({ status: EntryStatus.Deleting })).toBeFalse();
      expect(canDeleteEntry({ status: EntryStatus.Deleting })).toBeFalse();
    });
  });
});
