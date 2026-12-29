import {
  ChangeDetectionStrategy,
  Component,
  Input,
  OnChanges,
  SimpleChanges,
  inject,
} from '@angular/core';
import { CommonModule } from '@angular/common';
import { Entry } from '../../../core/models';
import { ModalService } from '../../../core/services/modal.service';
import { formatCoordinate, getOpenStreetMapUrl, sanitizeCoordinate } from '../../utils/coordinates';

/**
 * Renders a validated geographic coordinate. When map context inputs (`dbId`, `entry`,
 * `fieldName`) are supplied, clicking opens the in-app EntryMapModal; otherwise falls
 * back to an external OpenStreetMap link.
 */
@Component({
  selector: 'app-coordinate-link',
  standalone: true,
  imports: [CommonModule],
  template: `
    <a
      *ngIf="valid; else invalidTpl"
      [href]="osmUrl"
      target="_blank"
      rel="noopener noreferrer"
      [class.coordinate-detail-link]="variant === 'detail'"
      [class.coordinate-table-link]="variant === 'table'"
      (click)="onLinkClick($event)"
      [title]="
        hasMapContext
          ? 'Open location in map'
          : variant === 'detail'
            ? 'Open location in OpenStreetMap'
            : 'View in OpenStreetMap'
      "
      >📍 {{ formatted
      }}<span *ngIf="variant === 'detail' && !hasMapContext" class="external-icon"> ↗</span></a
    >
    <ng-template #invalidTpl>
      <ng-container *ngIf="fallback">{{ fallback }}</ng-container>
    </ng-template>
  `,
  styles: [
    `
      .coordinate-detail-link {
        display: inline-flex;
        align-items: center;
        gap: 0.35rem;
        color: var(--text-accent);
        text-decoration: none;
        font-weight: 500;
        transition: color 0.15s ease-in-out;
      }

      .coordinate-detail-link:hover {
        text-decoration: underline;
        color: var(--text-accent-hover);
      }

      .coordinate-detail-link .external-icon {
        font-size: 0.8em;
        opacity: 0.75;
      }

      .coordinate-table-link {
        color: var(--text-accent);
        text-decoration: none;
        font-weight: 500;
        display: inline-flex;
        align-items: center;
        gap: 0.25rem;
        white-space: nowrap;
      }

      .coordinate-table-link:hover {
        text-decoration: underline;
        color: var(--text-accent-hover);
      }
    `,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CoordinateLinkComponent implements OnChanges {
  @Input() value: unknown;
  @Input() variant: 'detail' | 'table' = 'detail';
  @Input() stopPropagation = false;
  @Input() fallback = 'N/A';
  @Input() dbId: string | null = null;
  @Input() entry: Entry | null = null;
  @Input() fieldName: string | null = null;
  @Input() siblingEntries: Entry[] = [];
  @Input() onSelectEntry?: (entry: Entry) => void;

  valid = false;
  formatted = '';
  osmUrl = '#';

  private readonly modalService = inject(ModalService, { optional: true });

  public get hasMapContext(): boolean {
    return !!this.modalService && !!this.dbId && !!this.entry && !!this.fieldName;
  }

  ngOnChanges(changes: SimpleChanges): void {
    if (changes['value']) {
      this.updateCoordinateState();
    }
  }

  onLinkClick(event: Event): void {
    if (this.stopPropagation) {
      event.stopPropagation();
    }
    const sanitized = sanitizeCoordinate(this.value);
    if (this.hasMapContext && sanitized) {
      event.preventDefault();
      this.modalService!.open('entryMapModal', {
        dbId: this.dbId!,
        entry: this.entry!,
        fieldName: this.fieldName!,
        coordinate: sanitized,
        siblingEntries: this.siblingEntries,
        onSelectEntry: this.onSelectEntry,
      });
    }
  }

  private updateCoordinateState(): void {
    const sanitized = sanitizeCoordinate(this.value);
    if (sanitized) {
      this.valid = true;
      this.formatted = formatCoordinate(sanitized);
      this.osmUrl = getOpenStreetMapUrl(sanitized);
    } else {
      this.valid = false;
      this.formatted = '';
      this.osmUrl = '#';
    }
  }
}
