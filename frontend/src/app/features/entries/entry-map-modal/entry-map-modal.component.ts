import { CommonModule } from '@angular/common';
import {
  ChangeDetectionStrategy,
  ChangeDetectorRef,
  Component,
  DestroyRef,
  OnInit,
  inject,
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { Entry, EntryMapModalData } from '../../../core/models';
import { ModalService } from '../../../core/services/modal.service';
import { ModalComponent } from '../../../shared/components/modal/modal.component';
import {
  EntryMapComponent,
  EntryMapMarkerItem,
  buildCoordinateMarkers,
} from '../../../shared/components/entry-map/entry-map.component';
import { formatCoordinate, getOpenStreetMapUrl, isCoordinate } from '../../../shared/utils/coordinates';

@Component({
  selector: 'app-entry-map-modal',
  standalone: true,
  imports: [CommonModule, ModalComponent, EntryMapComponent],
  templateUrl: './entry-map-modal.component.html',
  styleUrls: ['./entry-map-modal.component.css'],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class EntryMapModalComponent implements OnInit {
  public static readonly MODAL_ID = 'entryMapModal';

  public data: EntryMapModalData | null = null;
  public showSiblings = true;
  public markers: EntryMapMarkerItem[] = [];
  public siblingCount = 0;
  public selectedEntry: Entry | null = null;
  public osmUrl = '#';
  public formattedCoord = '';

  private readonly modalService = inject(ModalService);
  private readonly cdr = inject(ChangeDetectorRef);
  private readonly destroyRef = inject(DestroyRef);

  ngOnInit(): void {
    this.modalService
      .getModalEvents(EntryMapModalComponent.MODAL_ID)
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe((event) => {
        if (event.action === 'open' && event.data) {
          this.data = event.data;
          this.showSiblings = true;
          this.selectedEntry = event.data.entry;
          this.updateCoordinateDisplay(event.data.coordinate);
          this.rebuildMarkers();
          this.cdr.markForCheck();
        } else if (event.action === 'close') {
          this.data = null;
          this.markers = [];
          this.selectedEntry = null;
          this.siblingCount = 0;
          this.cdr.markForCheck();
        }
      });
  }

  public get modalTitle(): string {
    if (!this.data) {
      return 'Location Map';
    }
    return `Location — ${this.data.entry.filename || `Entry #${this.data.entry.id}`}`;
  }

  public toggleSiblings(): void {
    this.showSiblings = !this.showSiblings;
    this.rebuildMarkers();
    this.cdr.markForCheck();
  }

  public onEntrySelected(entry: Entry): void {
    this.selectedEntry = entry;
    const coord = entry.custom_fields?.[this.data?.fieldName ?? ''];
    if (isCoordinate(coord)) {
      this.updateCoordinateDisplay(coord);
    }
    this.cdr.markForCheck();
  }

  public onOpenDetails(entry: Entry): void {
    const callback = this.data?.onSelectEntry;
    this.closeModal();
    callback?.(entry);
  }

  public closeModal(): void {
    this.modalService.close(EntryMapModalComponent.MODAL_ID);
  }

  private updateCoordinateDisplay(coord: unknown): void {
    this.formattedCoord = formatCoordinate(coord);
    this.osmUrl = getOpenStreetMapUrl(coord);
  }

  private rebuildMarkers(): void {
    if (!this.data) {
      this.markers = [];
      this.siblingCount = 0;
      return;
    }

    const primary: EntryMapMarkerItem = {
      entry: this.data.entry,
      lat: this.data.coordinate.latitude,
      lng: this.data.coordinate.longitude,
      primary: true,
    };

    const siblingEntries = (this.data.siblingEntries ?? []).filter((s) => s.id !== this.data!.entry.id);
    const siblings = buildCoordinateMarkers(siblingEntries, this.data.fieldName);
    this.siblingCount = siblings.length;
    this.markers = this.showSiblings ? [primary, ...siblings] : [primary];
  }
}
