// frontend/src/app/core/models/enums.ts

export enum MediaType {
  Image = 'image',
  Audio = 'audio',
  Video = 'video',
  Generic = 'generic',
}

export const ALL_MEDIA_TYPES: readonly MediaType[] = [
  MediaType.Image,
  MediaType.Audio,
  MediaType.Video,
  MediaType.Generic,
];

export enum EntryStatus {
  Processing = 'processing',
  Queued = 'queued',
  Ready = 'ready',
  Error = 'error',
  Deleting = 'deleting',
}
