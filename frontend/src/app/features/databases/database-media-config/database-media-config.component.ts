import { Component, Input } from '@angular/core';
import { FormControl, FormGroup, ReactiveFormsModule } from '@angular/forms';
import {
  DatabaseConfig,
  MediaTypeConfig,
  normalizeDatabaseConfig,
} from '../../../core/models/database.model';
import { MediaType } from '../../../core/models/enums';
import { ToggleSwitchComponent } from '../../../shared/components/toggle-switch/toggle-switch.component';

type MediaTypeConfigFormGroup = FormGroup<{
  allowed: FormControl<boolean>;
  create_preview: FormControl<boolean>;
  auto_conversion: FormControl<string>;
}>;

export type DatabaseConfigFormGroup = FormGroup<{
  image: MediaTypeConfigFormGroup;
  audio: MediaTypeConfigFormGroup;
  video: MediaTypeConfigFormGroup;
  generic: FormGroup<{ allowed: FormControl<boolean> }>;
}>;

function buildMediaTypeGroup(cfg: MediaTypeConfig): MediaTypeConfigFormGroup {
  return new FormGroup({
    allowed: new FormControl(cfg.allowed, { nonNullable: true }),
    create_preview: new FormControl(cfg.create_preview, { nonNullable: true }),
    auto_conversion: new FormControl(cfg.auto_conversion, { nonNullable: true }),
  });
}

export function buildDatabaseConfigFormGroup(
  initial?: Partial<DatabaseConfig> | null,
): DatabaseConfigFormGroup {
  const cfg = normalizeDatabaseConfig(initial);
  return new FormGroup({
    image: buildMediaTypeGroup(cfg.image),
    audio: buildMediaTypeGroup(cfg.audio),
    video: buildMediaTypeGroup(cfg.video),
    generic: new FormGroup({
      allowed: new FormControl(cfg.generic.allowed, { nonNullable: true }),
    }),
  });
}

interface AutoConversionOption {
  value: string;
  label: string;
}

interface MediaCardMeta {
  type: MediaType;
  title: string;
  formats: string;
  supportsProcessing: boolean;
  conversionOptions: readonly AutoConversionOption[];
  conversionHint: string;
  allowedNote: string;
  blockedNote: string;
}

const DEFAULT_CONVERSION_HINT = 'Converts uploads to the selected format.';
const DEFAULT_BLOCKED_NOTE = 'New uploads of this type are blocked. Existing entries remain accessible.';

const MEDIA_CARDS: readonly MediaCardMeta[] = [
  {
    type: MediaType.Image,
    title: 'Images',
    formats: 'JPEG, PNG, GIF, WebP, AVIF',
    supportsProcessing: true,
    conversionOptions: [
      { value: '', label: 'None' },
      { value: 'image/jpeg', label: 'JPEG' },
      { value: 'image/webp', label: 'WebP' },
      { value: 'image/avif', label: 'AVIF' },
    ],
    conversionHint: DEFAULT_CONVERSION_HINT,
    allowedNote: '',
    blockedNote: DEFAULT_BLOCKED_NOTE,
  },
  {
    type: MediaType.Audio,
    title: 'Audio',
    formats: 'MP3, WAV, FLAC, Opus, OGG, M4A',
    supportsProcessing: true,
    conversionOptions: [
      { value: '', label: 'None' },
      { value: 'audio/flac', label: 'FLAC' },
      { value: 'audio/opus', label: 'Opus' },
    ],
    conversionHint: DEFAULT_CONVERSION_HINT,
    allowedNote: '',
    blockedNote: DEFAULT_BLOCKED_NOTE,
  },
  {
    type: MediaType.Video,
    title: 'Video',
    formats: 'MP4, WebM, OGG, MKV, MOV, AVI, FLV',
    supportsProcessing: true,
    conversionOptions: [
      { value: '', label: 'None' },
      { value: 'video/mp4', label: 'MP4 (H.264 codec)' },
      { value: 'video/webm', label: 'WebM (AV1 codec)' },
    ],
    conversionHint:
      'Converts uploads to the selected format. Transcoding video files can take significant time.',
    allowedNote: '',
    blockedNote: DEFAULT_BLOCKED_NOTE,
  },
  {
    type: MediaType.Generic,
    title: 'Other files',
    formats: 'PDF, ZIP, SVG, documents & binary files',
    supportsProcessing: false,
    conversionOptions: [],
    conversionHint: '',
    allowedNote: 'Stored as-is. Custom previews can still be uploaded manually per entry.',
    blockedNote: 'Unrecognized file types are blocked. Existing entries remain accessible.',
  },
];

@Component({
  selector: 'app-database-media-config',
  standalone: true,
  imports: [ReactiveFormsModule, ToggleSwitchComponent],
  templateUrl: './database-media-config.component.html',
  styleUrls: ['./database-media-config.component.css'],
})
export class DatabaseMediaConfigComponent {
  @Input() formGroup!: DatabaseConfigFormGroup;

  public readonly MediaType = MediaType;
  public readonly mediaCards = MEDIA_CARDS;

  public isAllowed(mt: MediaType): boolean {
    return Boolean(this.formGroup?.controls[mt].controls.allowed.value);
  }

  public get allBlocked(): boolean {
    if (!this.formGroup) {
      return false;
    }
    return this.mediaCards.every((card) => !this.isAllowed(card.type));
  }
}
