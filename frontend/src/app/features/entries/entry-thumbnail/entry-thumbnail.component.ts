import {
  ChangeDetectionStrategy,
  Component,
  EventEmitter,
  HostBinding,
  Input,
  OnChanges,
  Output,
} from '@angular/core';
import { CommonModule } from '@angular/common';
import { SecureImageDirective } from '../../../shared/directives/secure-image.directive';
import { Entry } from '../../../core/models/entry.model';
import { EntryStatus, MediaType } from '../../../core/models/enums';
import {
  formatMediaDuration,
  getGenericFileBadgeLabel,
  resolveEntryMediaType,
} from '../../../shared/utils/entry-domain';

/**
 * Renders the 4-state entry thumbnail preview (queued, processing, error, or ready/fallback image)
 * in either 'grid' (full-bleed tile) or 'list' (50x50 rounded preview) variant.
 */
@Component({
  selector: 'app-entry-thumbnail',
  standalone: true,
  imports: [CommonModule, SecureImageDirective],
  templateUrl: './entry-thumbnail.component.html',
  styleUrls: ['./entry-thumbnail.component.css'],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class EntryThumbnailComponent implements OnChanges {
  @Input() entry!: Entry;
  @Input() previewUrl = '';
  @Input() variant: 'grid' | 'list' = 'grid';
  @Input() failed = false;

  @Output() imageError = new EventEmitter<void>();
  @Output() aspectLoaded = new EventEmitter<number>();
  @Output() thumbnailClick = new EventEmitter<void>();

  public readonly EntryStatus = EntryStatus;
  public readonly MediaType = MediaType;

  public resolvedMediaType: MediaType = MediaType.Generic;
  public showMediaOverlay = false;
  public overlayText = '';
  public placeholderClass = 'grid-card-placeholder';

  ngOnChanges(): void {
    this.placeholderClass =
      this.variant === 'grid' ? 'grid-card-placeholder' : 'list-preview-placeholder';
    this.resolvedMediaType = resolveEntryMediaType(this.entry);
    this.showMediaOverlay = this.variant === 'grid' && this.resolvedMediaType !== MediaType.Image;

    switch (this.resolvedMediaType) {
      case MediaType.Video:
      case MediaType.Audio:
        this.overlayText = formatMediaDuration(this.entry?.media_fields?.duration);
        break;
      case MediaType.Generic:
        this.overlayText = getGenericFileBadgeLabel(this.entry);
        break;
      default:
        this.overlayText = '';
        break;
    }
  }

  @HostBinding('class.variant-grid')
  get isGridVariant(): boolean {
    return this.variant === 'grid';
  }

  @HostBinding('class.variant-list')
  get isListVariant(): boolean {
    return this.variant === 'list';
  }

  onImageClick(): void {
    this.thumbnailClick.emit();
  }
}
