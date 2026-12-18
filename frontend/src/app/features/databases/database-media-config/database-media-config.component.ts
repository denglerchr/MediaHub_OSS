import { CommonModule } from '@angular/common';
import { Component, Input } from '@angular/core';
import { FormControl, FormGroup, ReactiveFormsModule } from '@angular/forms';
import {
  DatabaseConfig,
  normalizeDatabaseConfig,
} from '../../../core/models/database.model';
import { MediaType } from '../../../core/models/enums';
import {
  AutoConversionOption,
  getAutoConversionOptions,
  getMediaConfigHint,
} from '../../../shared/utils/entry-domain';
import { ToggleSwitchComponent } from '../../../shared/components/toggle-switch/toggle-switch.component';

export type MediaTypeConfigFormGroup = FormGroup<{
  allowed: FormControl<boolean>;
  create_preview: FormControl<boolean>;
  auto_conversion: FormControl<string>;
}>;

export type GenericConfigFormGroup = FormGroup<{
  allowed: FormControl<boolean>;
}>;

export type DatabaseConfigFormGroup = FormGroup<{
  image: MediaTypeConfigFormGroup;
  audio: MediaTypeConfigFormGroup;
  video: MediaTypeConfigFormGroup;
  generic: GenericConfigFormGroup;
}>;

export function buildDatabaseConfigFormGroup(
  initial?: Partial<DatabaseConfig> | null,
): DatabaseConfigFormGroup {
  const cfg = normalizeDatabaseConfig(initial);
  return new FormGroup({
    image: new FormGroup({
      allowed: new FormControl(cfg.image.allowed, { nonNullable: true }),
      create_preview: new FormControl(cfg.image.create_preview, { nonNullable: true }),
      auto_conversion: new FormControl(cfg.image.auto_conversion, { nonNullable: true }),
    }),
    audio: new FormGroup({
      allowed: new FormControl(cfg.audio.allowed, { nonNullable: true }),
      create_preview: new FormControl(cfg.audio.create_preview, { nonNullable: true }),
      auto_conversion: new FormControl(cfg.audio.auto_conversion, { nonNullable: true }),
    }),
    video: new FormGroup({
      allowed: new FormControl(cfg.video.allowed, { nonNullable: true }),
      create_preview: new FormControl(cfg.video.create_preview, { nonNullable: true }),
      auto_conversion: new FormControl(cfg.video.auto_conversion, { nonNullable: true }),
    }),
    generic: new FormGroup({
      allowed: new FormControl(cfg.generic.allowed, { nonNullable: true }),
    }),
  });
}

export function extractDatabaseConfig(group: DatabaseConfigFormGroup): DatabaseConfig {
  return normalizeDatabaseConfig(group.getRawValue());
}

export function patchDatabaseConfigFormGroup(
  group: DatabaseConfigFormGroup,
  cfg?: Partial<DatabaseConfig> | null,
): void {
  group.patchValue(normalizeDatabaseConfig(cfg));
}

interface MediaCardMeta {
  type: MediaType;
  title: string;
  formats: string;
  supportsProcessing: boolean;
  conversionOptions: readonly AutoConversionOption[];
  conversionHint: string;
}

const MEDIA_CARDS: readonly MediaCardMeta[] = [
  {
    type: MediaType.Image,
    title: 'Images',
    formats: 'JPEG, PNG, GIF, WebP, AVIF',
    supportsProcessing: true,
    conversionOptions: getAutoConversionOptions(MediaType.Image),
    conversionHint: getMediaConfigHint(MediaType.Image),
  },
  {
    type: MediaType.Audio,
    title: 'Audio',
    formats: 'MP3, WAV, FLAC, Opus, OGG, M4A',
    supportsProcessing: true,
    conversionOptions: getAutoConversionOptions(MediaType.Audio),
    conversionHint: getMediaConfigHint(MediaType.Audio),
  },
  {
    type: MediaType.Video,
    title: 'Video',
    formats: 'MP4, WebM, OGG, MKV, MOV, AVI, FLV',
    supportsProcessing: true,
    conversionOptions: getAutoConversionOptions(MediaType.Video),
    conversionHint: getMediaConfigHint(MediaType.Video),
  },
  {
    type: MediaType.Generic,
    title: 'Other files',
    formats: 'PDF, ZIP, SVG, documents & binary files',
    supportsProcessing: false,
    conversionOptions: [],
    conversionHint: '',
  },
];

@Component({
  selector: 'app-database-media-config',
  standalone: true,
  imports: [CommonModule, ReactiveFormsModule, ToggleSwitchComponent],
  templateUrl: './database-media-config.component.html',
  styleUrls: ['./database-media-config.component.css'],
})
export class DatabaseMediaConfigComponent {
  @Input() formGroup!: DatabaseConfigFormGroup;
  @Input() headingStyle: 'h4' | 'sub-heading' = 'h4';
  @Input() headingText = 'Media Types & Processing';

  public readonly MediaType = MediaType;
  public readonly mediaCards = MEDIA_CARDS;

  public getTypeGroup(mt: MediaType): FormGroup {
    return this.formGroup.get(mt) as FormGroup;
  }

  public isAllowed(mt: MediaType): boolean {
    return Boolean(this.getTypeGroup(mt)?.get('allowed')?.value);
  }

  public get allBlocked(): boolean {
    if (!this.formGroup) {
      return false;
    }
    return this.mediaCards.every((card) => !this.isAllowed(card.type));
  }
}
