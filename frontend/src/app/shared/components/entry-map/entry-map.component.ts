import { CommonModule } from '@angular/common';
import {
  AfterViewInit,
  ChangeDetectionStrategy,
  ChangeDetectorRef,
  Component,
  DestroyRef,
  ElementRef,
  EventEmitter,
  Input,
  NgZone,
  OnChanges,
  OnDestroy,
  Output,
  SimpleChanges,
  ViewChild,
  inject,
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { HttpClient } from '@angular/common/http';
import { Subscription, of } from 'rxjs';
import { catchError, shareReplay } from 'rxjs/operators';
import type * as Leaflet from 'leaflet';
import { CoordinateBoundingBox, Entry } from '../../../core/models';
import { EntryService } from '../../../core/services/entry.service';
import { ImageCacheService } from '../../../core/services/image-cache.service';
import { EntryMapMarkerItem, buildCoordinateMarkers, formatCoordinate } from '../../utils/coordinates';
import { formatEntryMediaType } from '../../utils/entry-domain';
import { MapPoint, clusterMapPoints, normalizeBoundingBox } from '../../utils/map-clustering';

export type { EntryMapMarkerItem };
export { buildCoordinateMarkers };

const WORLD_GEOJSON_URL = 'assets/maps/world-110m.geojson';
const OSM_TILE_URL = 'https://tile.openstreetmap.org/{z}/{x}/{y}.png';
const MAX_TILE_ERRORS_BEFORE_OFFLINE = 4;
const ONLINE_STACK_ZOOM = 17;
const OFFLINE_STACK_ZOOM = 7;

let cachedWorldGeoJson$: ReturnType<HttpClient['get']> | null = null;

@Component({
  selector: 'app-entry-map',
  standalone: true,
  imports: [CommonModule],
  templateUrl: './entry-map.component.html',
  styleUrls: ['./entry-map.component.css'],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class EntryMapComponent implements AfterViewInit, OnChanges, OnDestroy {
  @Input() dbId = '';
  @Input() markers: EntryMapMarkerItem[] = [];
  @Input() focusEntryId: number | null = null;
  @Input() height = '420px';
  @Input() showAreaFilterControls = false;
  @Input() hasActiveAreaFilter = false;
  @Input() fitOnMarkersChange = true;
  @Input() enablePopups = true;

  @Output() entrySelected = new EventEmitter<Entry>();
  @Output() entryOpenDetails = new EventEmitter<Entry>();
  @Output() areaFilterRequested = new EventEmitter<CoordinateBoundingBox>();
  @Output() areaFilterCleared = new EventEmitter<void>();

  @ViewChild('mapContainer', { static: true }) mapContainer!: ElementRef<HTMLDivElement>;

  public isLoadingMap = true;
  public isOfflineMode = false;
  public userForcedOffline = false;
  public osmLoadFailed = false;

  private L: typeof Leaflet | null = null;
  private map: Leaflet.Map | null = null;
  private osmLayer: Leaflet.TileLayer | null = null;
  private offlineLayer: Leaflet.GeoJSON | null = null;
  private worldGeoJson: GeoJSON.GeoJsonObject | null = null;
  private markerLayer: Leaflet.LayerGroup | null = null;
  private resizeObserver: ResizeObserver | null = null;
  private tileErrorCount = 0;
  private tileLoadedAny = false;
  private destroyed = false;
  private popupImageSub?: Subscription;
  private retainedPopupUrl: string | null = null;
  private hasFittedOnce = false;
  private isFittingView = false;

  private readonly destroyRef = inject(DestroyRef);
  private readonly cdr = inject(ChangeDetectorRef);
  private readonly ngZone = inject(NgZone);
  private readonly http = inject(HttpClient);
  private readonly entryService = inject(EntryService);
  private readonly imageCacheService = inject(ImageCacheService);

  ngAfterViewInit(): void {
    void this.initMap();
  }

  ngOnChanges(changes: SimpleChanges): void {
    if (changes['markers'] || changes['focusEntryId']) {
      this.renderMarkers(this.fitOnMarkersChange || !this.hasFittedOnce);
    }
  }

  private async initMap(): Promise<void> {
    try {
      const leafletMod = await import('leaflet');
      if (this.destroyed) {
        return;
      }
      this.L = (leafletMod.default ?? leafletMod) as typeof Leaflet;
      const L = this.L;

      const map = this.ngZone.runOutsideAngular(() =>
        L.map(this.mapContainer.nativeElement, {
          worldCopyJump: true,
          zoomControl: true,
          preferCanvas: true,
          zoomAnimation: false,
          wheelDebounceTime: 80,
          minZoom: 1,
          maxZoom: 19,
          center: [20, 0],
          zoom: 2,
        }),
      );
      this.map = map;

      this.markerLayer = L.layerGroup().addTo(map);
      map.on('zoomend', () => {
        if (!this.isFittingView) {
          this.renderMarkers(false);
        }
      });
      map.on('popupclose', () => this.clearPopupImageSub());

      if (typeof ResizeObserver !== 'undefined') {
        this.ngZone.runOutsideAngular(() => {
          this.resizeObserver = new ResizeObserver(() => {
            this.map?.invalidateSize({ animate: false });
          });
          this.resizeObserver.observe(this.mapContainer.nativeElement);
        });
      }

      if (typeof navigator !== 'undefined' && navigator.onLine === false) {
        this.isOfflineMode = true;
        this.osmLoadFailed = true;
        this.attachOfflineLayer();
      } else {
        this.attachOsmLayer();
      }

      this.isLoadingMap = false;
      this.renderMarkers(true);
      this.cdr.markForCheck();
    } catch {
      this.isLoadingMap = false;
      this.isOfflineMode = true;
      this.attachOfflineLayer();
      this.cdr.markForCheck();
    }
  }

  private attachOfflineLayer(): void {
    if (!this.L || !this.map || this.destroyed || !this.isOfflineMode || this.offlineLayer) {
      return;
    }
    const L = this.L;
    const map = this.map;
    const addGeoJson = (geo: GeoJSON.GeoJsonObject) => {
      if (!this.isOfflineMode || this.offlineLayer || this.destroyed || !this.map) {
        return;
      }
      this.ngZone.runOutsideAngular(() => {
        this.offlineLayer = L.geoJSON(geo, {
          interactive: false,
          style: {
            color: '#64748b',
            weight: 0.8,
            fillColor: '#334155',
            fillOpacity: 0.85,
          },
        }).addTo(map);
      });
    };

    if (this.worldGeoJson) {
      addGeoJson(this.worldGeoJson);
      return;
    }

    if (!cachedWorldGeoJson$) {
      cachedWorldGeoJson$ = this.http.get(WORLD_GEOJSON_URL).pipe(
        catchError(() => {
          cachedWorldGeoJson$ = null;
          return of(null);
        }),
        shareReplay(1),
      );
    }
    cachedWorldGeoJson$.pipe(takeUntilDestroyed(this.destroyRef)).subscribe((geo) => {
      if (!geo || this.destroyed) {
        return;
      }
      this.worldGeoJson = geo as GeoJSON.GeoJsonObject;
      addGeoJson(this.worldGeoJson);
    });
  }

  private detachOfflineLayer(): void {
    if (this.offlineLayer && this.map) {
      this.map.removeLayer(this.offlineLayer);
    }
    this.offlineLayer = null;
  }

  private attachOsmLayer(): void {
    if (!this.L || !this.map || this.osmLayer) {
      return;
    }
    this.detachOfflineLayer();
    this.tileErrorCount = 0;
    this.tileLoadedAny = false;
    this.osmLoadFailed = false;
    this.isOfflineMode = false;

    const L = this.L;
    const map = this.map;
    const layer = L.tileLayer(OSM_TILE_URL, {
      maxZoom: 19,
      attribution: '&copy; OpenStreetMap contributors',
    });

    layer.on('tileload', () => {
      this.tileLoadedAny = true;
      this.tileErrorCount = 0;
      if (this.osmLoadFailed || this.isOfflineMode) {
        this.ngZone.run(() => {
          this.osmLoadFailed = false;
          this.isOfflineMode = false;
          this.detachOfflineLayer();
          this.renderMarkers(false);
          this.cdr.markForCheck();
        });
      }
    });

    layer.on('tileerror', () => {
      this.tileErrorCount++;
      if (!this.tileLoadedAny && this.tileErrorCount >= MAX_TILE_ERRORS_BEFORE_OFFLINE) {
        this.ngZone.run(() => {
          this.detachOsmLayer();
          this.osmLoadFailed = true;
          this.isOfflineMode = true;
          this.attachOfflineLayer();
          this.renderMarkers(false);
          this.cdr.markForCheck();
        });
      }
    });

    this.ngZone.runOutsideAngular(() => {
      layer.addTo(map);
    });
    this.osmLayer = layer;
  }

  private detachOsmLayer(): void {
    const layer = this.osmLayer;
    this.osmLayer = null;
    if (layer && this.map) {
      layer.off('tileload');
      layer.off('tileerror');
      this.map.removeLayer(layer);
    }
  }

  public toggleOfflineMode(): void {
    if (this.isOfflineMode) {
      this.retryOnlineTiles();
      return;
    }
    this.userForcedOffline = true;
    this.detachOsmLayer();
    this.isOfflineMode = true;
    this.attachOfflineLayer();
    this.renderMarkers(false);
    this.cdr.markForCheck();
  }

  public retryOnlineTiles(): void {
    this.userForcedOffline = false;
    this.detachOfflineLayer();
    this.detachOsmLayer();
    this.attachOsmLayer();
    this.renderMarkers(false);
    this.cdr.markForCheck();
  }

  public onFilterVisibleArea(): void {
    if (!this.map) {
      return;
    }
    const bounds = this.map.getBounds();
    const box = normalizeBoundingBox(
      bounds.getSouth(),
      bounds.getNorth(),
      bounds.getWest(),
      bounds.getEast(),
    );
    this.areaFilterRequested.emit(box);
  }

  public onClearAreaFilter(): void {
    this.areaFilterCleared.emit();
  }

  public invalidateSize(): void {
    this.map?.invalidateSize({ animate: false });
  }

  private renderMarkers(shouldFit: boolean): void {
    if (!this.L || !this.map || !this.markerLayer) {
      return;
    }
    const L = this.L;
    const map = this.map;
    const markerLayer = this.markerLayer;

    this.ngZone.runOutsideAngular(() => {
      markerLayer.clearLayers();
      this.clearPopupImageSub();

      if (this.markers.length === 0) {
        return;
      }

      if (shouldFit) {
        this.isFittingView = true;
        try {
          this.fitViewToMarkers();
          this.hasFittedOnce = true;
        } finally {
          this.isFittingView = false;
        }
      }

      const zoom = map.getZoom();
      const points: MapPoint<EntryMapMarkerItem>[] = this.markers.map((m) => ({
        id: m.entry.id,
        lat: m.lat,
        lng: m.lng,
        data: m,
      }));

      const stackZoom = this.isOfflineMode ? OFFLINE_STACK_ZOOM : ONLINE_STACK_ZOOM;
      const clusters = clusterMapPoints(points, zoom, 56, stackZoom);
      const hasPrimaryFocus = this.focusEntryId !== null || this.markers.some((m) => !!m.primary);

      for (const cluster of clusters) {
        if (cluster.isCluster && !cluster.isStackedPin) {
          const icon = L.divIcon({
            className: 'mh-map-cluster-icon',
            html: `<div class="mh-cluster-badge">${cluster.count}</div>`,
            iconSize: [36, 36],
            iconAnchor: [18, 18],
          });
          const marker = L.marker([cluster.lat, cluster.lng], { icon });
          marker.on('click', () => {
            const b = L.latLngBounds(
              [cluster.bounds.min_lat, cluster.bounds.min_lng],
              [cluster.bounds.max_lat, cluster.bounds.max_lng],
            );
            const maxClickZoom = this.isOfflineMode ? OFFLINE_STACK_ZOOM : 18;
            map.fitBounds(b.pad(0.2), { maxZoom: Math.min(maxClickZoom, map.getZoom() + 3) });
          });
          marker.addTo(markerLayer);
        } else if (cluster.isCluster && cluster.isStackedPin) {
          const items = cluster.points.map((p) => p.data);
          const primaryIdx = items.findIndex(
            (i) => !!i.primary || (this.focusEntryId !== null && i.entry.id === this.focusEntryId),
          );
          const isPrimary = primaryIdx !== -1;
          const initialIndex = isPrimary ? primaryIdx : 0;
          const variant: 'default' | 'primary' | 'sibling' = isPrimary
            ? 'primary'
            : hasPrimaryFocus
              ? 'sibling'
              : 'default';
          const iconSize: [number, number] =
            variant === 'primary' ? [34, 44] : variant === 'sibling' ? [28, 36] : [32, 42];
          const iconAnchor: [number, number] =
            variant === 'primary' ? [17, 42] : variant === 'sibling' ? [14, 34] : [16, 40];
          const popupAnchor: [number, number] =
            variant === 'primary' ? [0, -40] : variant === 'sibling' ? [0, -32] : [0, -38];
          const icon = L.divIcon({
            className: 'mh-map-pin-icon',
            html: EntryMapComponent.buildTeardropPinHtml(variant, items.length),
            iconSize,
            iconAnchor,
            popupAnchor,
          });
          const marker = L.marker([cluster.lat, cluster.lng], {
            icon,
            zIndexOffset: isPrimary ? 500 : 0,
          });
          marker.on('click', () => {
            this.ngZone.run(() => this.entrySelected.emit(items[initialIndex].entry));
          });
          if (this.enablePopups) {
            marker.bindPopup(() => this.buildSafePopupElement(items, initialIndex), {
              maxWidth: 250,
            });
          }
          marker.addTo(markerLayer);
        } else {
          const item = cluster.points[0].data;
          const isPrimary =
            !!item.primary || (this.focusEntryId !== null && item.entry.id === this.focusEntryId);
          const variant: 'default' | 'primary' | 'sibling' = isPrimary
            ? 'primary'
            : hasPrimaryFocus
              ? 'sibling'
              : 'default';
          const iconSize: [number, number] =
            variant === 'primary' ? [30, 40] : variant === 'sibling' ? [24, 32] : [26, 34];
          const iconAnchor: [number, number] =
            variant === 'primary' ? [15, 38] : variant === 'sibling' ? [12, 30] : [13, 32];
          const popupAnchor: [number, number] =
            variant === 'primary' ? [0, -36] : variant === 'sibling' ? [0, -28] : [0, -30];
          const icon = L.divIcon({
            className: 'mh-map-pin-icon',
            html: EntryMapComponent.buildTeardropPinHtml(variant),
            iconSize,
            iconAnchor,
            popupAnchor,
          });
          const marker = L.marker([item.lat, item.lng], {
            icon,
            zIndexOffset: isPrimary ? 500 : 0,
          });
          marker.on('click', () => {
            this.ngZone.run(() => this.entrySelected.emit(item.entry));
          });
          if (this.enablePopups) {
            marker.bindPopup(() => this.buildSafePopupElement([item], 0), { maxWidth: 250 });
          }
          marker.addTo(markerLayer);
        }
      }
    });
  }

  private static buildTeardropPinHtml(
    variant: 'default' | 'primary' | 'sibling',
    count?: number,
  ): string {
    const halo = variant === 'primary' ? '<span class="mh-pin-halo"></span>' : '';
    let inner = '<circle class="mh-pin-dot" cx="14" cy="14" r="4.8"/>';
    if (count !== undefined) {
      const label = count > 99 ? '99+' : String(count);
      const fontSize = label.length >= 3 ? '7.8' : label.length === 2 ? '9.5' : '11.5';
      inner = `<text class="mh-pin-count" x="14" y="14.5" text-anchor="middle" dominant-baseline="central" font-size="${fontSize}">${label}</text>`;
    }
    return `<div class="mh-pin-wrap mh-pin-${variant}">${halo}<svg class="mh-pin-svg" viewBox="0 0 28 38" width="100%" height="100%" aria-hidden="true"><path class="mh-pin-body" d="M14 2C7.4 2 2 7.3 2 13.8 2 22.8 14 36 14 36s12-13.2 12-22.2C26 7.3 20.6 2 14 2z"/>${inner}</svg></div>`;
  }

  private fitViewToMarkers(): void {
    if (!this.L || !this.map || this.markers.length === 0) {
      return;
    }
    const focusItem =
      this.focusEntryId !== null
        ? this.markers.find((m) => m.entry.id === this.focusEntryId)
        : undefined;

    const singleTarget = focusItem ?? (this.markers.length === 1 ? this.markers[0] : null);
    if (singleTarget) {
      const onlineZoom = focusItem ? (this.markers.length === 1 ? 13 : 11) : 12;
      this.map.setView([singleTarget.lat, singleTarget.lng], this.isOfflineMode ? 5 : onlineZoom);
      return;
    }
    const bounds = this.L.latLngBounds(this.markers.map((m) => [m.lat, m.lng] as [number, number]));
    this.map.fitBounds(bounds.pad(0.2), { maxZoom: this.isOfflineMode ? 7 : 14 });
  }

  /**
   * Builds popup content purely via DOM APIs (`textContent`) so filenames/metadata
   * can never inject HTML into Leaflet popups. Supports an in-place carousel pager
   * when multiple co-located or stacked entries are passed.
   */
  private buildSafePopupElement(items: EntryMapMarkerItem[], initialIndex = 0): HTMLElement {
    const container = document.createElement('div');
    container.className = 'mh-map-popup';
    this.L?.DomEvent.disableClickPropagation(container);

    let currentIndex = Math.max(0, Math.min(initialIndex, items.length - 1));
    let counterEl: HTMLElement | null = null;

    if (items.length > 1) {
      const pager = document.createElement('div');
      pager.className = 'mh-map-popup-pager';

      const prevBtn = document.createElement('button');
      prevBtn.type = 'button';
      prevBtn.className = 'mh-map-popup-nav';
      prevBtn.textContent = '\u2039';
      prevBtn.setAttribute('aria-label', 'Previous entry');

      counterEl = document.createElement('span');
      counterEl.className = 'mh-map-popup-counter';

      const nextBtn = document.createElement('button');
      nextBtn.type = 'button';
      nextBtn.className = 'mh-map-popup-nav';
      nextBtn.textContent = '\u203a';
      nextBtn.setAttribute('aria-label', 'Next entry');

      const step = (delta: number) => (ev: Event) => {
        ev.stopPropagation();
        currentIndex = (currentIndex + delta + items.length) % items.length;
        renderCurrent();
        this.ngZone.run(() => this.entrySelected.emit(items[currentIndex].entry));
      };
      prevBtn.addEventListener('click', step(-1));
      nextBtn.addEventListener('click', step(1));

      pager.appendChild(prevBtn);
      pager.appendChild(counterEl);
      pager.appendChild(nextBtn);
      container.appendChild(pager);
    }

    const img = document.createElement('img');
    img.className = 'mh-map-popup-thumb';
    img.style.display = 'none';
    container.appendChild(img);

    const title = document.createElement('div');
    title.className = 'mh-map-popup-title';
    container.appendChild(title);

    const meta = document.createElement('div');
    meta.className = 'mh-map-popup-meta';
    container.appendChild(meta);

    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'mh-map-popup-btn';
    btn.textContent = 'Open Details';
    btn.addEventListener('click', (ev) => {
      ev.stopPropagation();
      this.ngZone.run(() => this.entryOpenDetails.emit(items[currentIndex].entry));
    });
    container.appendChild(btn);

    const renderCurrent = () => {
      const item = items[currentIndex];
      if (counterEl) {
        counterEl.textContent = `${currentIndex + 1} / ${items.length}`;
      }

      this.clearPopupImageSub();
      if (this.dbId && (item.entry.preview_filesize ?? 0) > 0) {
        img.alt = item.entry.filename || `Entry ${item.entry.id}`;
        img.style.display = 'none';
        img.removeAttribute('src');
        const previewUrl = this.entryService.getEntryPreviewUrl(this.dbId, item.entry.id);
        this.retainedPopupUrl = previewUrl;
        this.imageCacheService.retain(previewUrl);
        this.popupImageSub = this.imageCacheService.getBlobUrl(previewUrl).subscribe({
          next: (url) => {
            img.src = url;
            img.style.display = 'block';
          },
          error: () => {
            img.style.display = 'none';
            img.removeAttribute('src');
          },
        });
      } else {
        img.style.display = 'none';
        img.removeAttribute('src');
      }

      title.textContent = item.entry.filename || `Entry #${item.entry.id}`;
      meta.textContent = `${formatEntryMediaType(item.entry)} · ${formatCoordinate({
        latitude: item.lat,
        longitude: item.lng,
      })}`;
    };

    renderCurrent();
    return container;
  }

  private clearPopupImageSub(): void {
    if (this.popupImageSub) {
      this.popupImageSub.unsubscribe();
      this.popupImageSub = undefined;
    }
    if (this.retainedPopupUrl) {
      this.imageCacheService.release(this.retainedPopupUrl);
      this.retainedPopupUrl = null;
    }
  }

  ngOnDestroy(): void {
    this.destroyed = true;
    this.clearPopupImageSub();
    this.resizeObserver?.disconnect();
    this.resizeObserver = null;
    this.detachOsmLayer();
    this.detachOfflineLayer();
    this.map?.remove();
    this.map = null;
    this.markerLayer = null;
  }
}
