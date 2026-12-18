import { createDefaultDatabaseConfig } from '../../core/models/database.model';
import { EntryStatus, MediaType } from '../../core/models/enums';
import {
  MEDIA_TYPE_MEDIA_FIELDS,
  canDeleteEntry,
  canEditEntry,
  formatMediaDuration,
  getAutoConversionOptions,
  getGenericFileBadgeLabel,
  getMediaConfigHint,
  getMediaFieldsForMediaType,
  getVisibleMediaFields,
  isEntryBusy,
  isEntryDeleting,
  isEntryError,
  isEntryProcessing,
  isEntryQueued,
  isEntryReady,
  resolveEntryMediaType,
  supportsAutoPreview,
} from './entry-domain';

describe('entry-domain utilities', () => {
  describe('MEDIA_TYPE_MEDIA_FIELDS & getMediaFieldsForMediaType', () => {
    it('maps every MediaType to its media metadata fields', () => {
      expect(MEDIA_TYPE_MEDIA_FIELDS).toEqual({
        [MediaType.Image]: ['width', 'height'],
        [MediaType.Audio]: ['duration', 'channels'],
        [MediaType.Video]: ['width', 'height', 'duration'],
        [MediaType.Generic]: [],
      });

      expect(getMediaFieldsForMediaType(MediaType.Image)).toEqual(['width', 'height']);
      expect(getMediaFieldsForMediaType('audio')).toEqual(['duration', 'channels']);
      expect(getMediaFieldsForMediaType('video')).toEqual(['width', 'height', 'duration']);
      expect(getMediaFieldsForMediaType('generic')).toEqual([]);
      expect(getMediaFieldsForMediaType(undefined)).toEqual([]);
      expect(getMediaFieldsForMediaType('toString')).toEqual([]);
    });

    it('computes visible media fields from allowed types and present entries', () => {
      const cfg = createDefaultDatabaseConfig();
      cfg.audio.allowed = false;
      cfg.video.allowed = false;

      expect(getVisibleMediaFields(cfg, [])).toEqual(['width', 'height']);
      expect(
        getVisibleMediaFields(cfg, [
          { media_type: MediaType.Audio, media_fields: { duration: 12, channels: 2 } },
        ]),
      ).toEqual(['width', 'height', 'duration', 'channels']);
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

  describe('supportsAutoPreview', () => {
    it('returns true for image, audio, and video, and false for generic/unknown', () => {
      expect(supportsAutoPreview(MediaType.Image)).toBeTrue();
      expect(supportsAutoPreview('audio')).toBeTrue();
      expect(supportsAutoPreview('video')).toBeTrue();
      expect(supportsAutoPreview(MediaType.Generic)).toBeFalse();
      expect(supportsAutoPreview(undefined)).toBeFalse();
      expect(supportsAutoPreview('other')).toBeFalse();
    });
  });

  describe('getAutoConversionOptions & getMediaConfigHint', () => {
    it('returns expected conversion options per media type', () => {
      expect(getAutoConversionOptions(MediaType.Image)).toEqual([
        { value: '', label: 'None' },
        { value: 'image/jpeg', label: 'JPEG' },
        { value: 'image/webp', label: 'WebP' },
        { value: 'image/avif', label: 'AVIF' },
      ]);
      expect(getAutoConversionOptions('audio')).toEqual([
        { value: '', label: 'None' },
        { value: 'audio/flac', label: 'FLAC' },
        { value: 'audio/opus', label: 'Opus' },
      ]);
      expect(getAutoConversionOptions('video')).toEqual([
        { value: '', label: 'None' },
        { value: 'video/mp4', label: 'MP4 (H.264 codec)' },
        { value: 'video/webm', label: 'WebM (AV1 codec)' },
      ]);
      expect(getAutoConversionOptions(MediaType.Generic)).toEqual([]);
      expect(getAutoConversionOptions(null)).toEqual([]);
      expect(getAutoConversionOptions(undefined)).toEqual([]);
      expect(getAutoConversionOptions('toString')).toEqual([]);
    });

    it('returns video-specific hint for video and generic hint otherwise', () => {
      expect(getMediaConfigHint(MediaType.Video)).toBe(
        'Converts uploads to the selected format. Transcoding video files can take significant time.',
      );
      expect(getMediaConfigHint('video')).toBe(
        'Converts uploads to the selected format. Transcoding video files can take significant time.',
      );
      expect(getMediaConfigHint(MediaType.Image)).toBe(
        'Converts uploads to the selected format.',
      );
      expect(getMediaConfigHint('audio')).toBe('Converts uploads to the selected format.');
      expect(getMediaConfigHint(null)).toBe('Converts uploads to the selected format.');
      expect(getMediaConfigHint(undefined)).toBe('Converts uploads to the selected format.');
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
