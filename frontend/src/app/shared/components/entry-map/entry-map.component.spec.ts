import { HttpClient } from '@angular/common/http';
import { SimpleChange } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import type * as Leaflet from 'leaflet';
import { of } from 'rxjs';
import { Entry } from '../../../core/models';
import { EntryStatus, MediaType } from '../../../core/models/enums';
import { EntryService } from '../../../core/services/entry.service';
import { ImageCacheService } from '../../../core/services/image-cache.service';
import { EntryMapComponent, EntryMapMarkerItem } from './entry-map.component';

function makeMarker(id: number, lat: number, lng: number, previewSize = 1024): EntryMapMarkerItem {
  const entry: Entry = {
    id,
    timestamp: 1700000000 + id,
    created_at: 1700000000 + id,
    updated_at: 1700000000 + id,
    status: EntryStatus.Ready,
    media_type: MediaType.Image,
    filename: `photo-${id}.jpg`,
    preview_filesize: previewSize,
  };
  return { entry, lat, lng };
}

describe('EntryMapComponent', () => {
  let fixture: ComponentFixture<EntryMapComponent>;
  let component: EntryMapComponent;
  let imageCacheSpy: jasmine.SpyObj<ImageCacheService>;

  beforeEach(async () => {
    imageCacheSpy = jasmine.createSpyObj<ImageCacheService>('ImageCacheService', [
      'retain',
      'release',
      'getBlobUrl',
    ]);
    imageCacheSpy.getBlobUrl.and.callFake((url: string) => of(`blob:${url}`));

    await TestBed.configureTestingModule({
      imports: [EntryMapComponent],
      providers: [
        {
          provide: HttpClient,
          useValue: {
            get: () => of({ type: 'FeatureCollection', features: [] }),
          },
        },
        {
          provide: EntryService,
          useValue: {
            getEntryPreviewUrl: (dbId: string, id: number) => `/preview/${dbId}/${id}`,
          },
        },
        {
          provide: ImageCacheService,
          useValue: imageCacheSpy,
        },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(EntryMapComponent);
    component = fixture.componentInstance;
    component.height = '300px';
    component.dbId = 'db1';
    fixture.detectChanges();
  });

  afterEach(() => {
    fixture.destroy();
  });

  async function waitForMap(): Promise<Leaflet.Map> {
    for (let i = 0; i < 40; i++) {
      const map = (component as unknown as { map: Leaflet.Map | null }).map;
      if (map) {
        return map;
      }
      await new Promise<void>((resolve) => setTimeout(resolve, 20));
    }
    throw new Error('Leaflet map did not initialize in time');
  }

  it('zooms cleanly after detaching and re-attaching the OSM layer', async () => {
    const map = await waitForMap();

    // Ensure initial online layer exists (even if browser reports offline).
    if (component.isOfflineMode) {
      component.retryOnlineTiles();
    }
    expect(component.isOfflineMode).toBeFalse();

    // Switch OSM -> Offline: must NOT wipe Leaflet's internal remove listeners.
    component.toggleOfflineMode();
    expect(component.isOfflineMode).toBeTrue();

    expect(() => map.setZoom(4)).not.toThrow();
    expect(map.getZoom()).toBe(4);
    expect(() => map.zoomIn()).not.toThrow();
    expect(map.getZoom()).toBe(5);
    expect(() => map.zoomOut()).not.toThrow();
    expect(map.getZoom()).toBe(4);

    // Switch Offline -> OSM and zoom again.
    component.toggleOfflineMode();
    expect(component.isOfflineMode).toBeFalse();

    expect(() => map.zoomIn()).not.toThrow();
    expect(map.getZoom()).toBe(5);
    expect(() => map.zoomOut()).not.toThrow();
    expect(map.getZoom()).toBe(4);
  });

  it('renders co-located markers as a single numbered teardrop and steps through the carousel popup', async () => {
    await waitForMap();

    const m1 = makeMarker(1, 48.137, 11.576, 100);
    const m2 = makeMarker(2, 48.137, 11.576, 0);
    const m3 = makeMarker(3, 48.137, 11.576, 200);
    component.markers = [m1, m2, m3];
    component.ngOnChanges({ markers: new SimpleChange([], component.markers, false) });
    fixture.detectChanges();

    const hostEl: HTMLElement = fixture.nativeElement;
    expect(hostEl.querySelectorAll('.mh-cluster-badge').length).toBe(0);
    const countNodes = hostEl.querySelectorAll('.mh-pin-count');
    expect(countNodes.length).toBe(1);
    expect(countNodes[0].textContent).toBe('3');

    const selected: Entry[] = [];
    const opened: Entry[] = [];
    component.entrySelected.subscribe((e) => selected.push(e));
    component.entryOpenDetails.subscribe((e) => opened.push(e));

    const markerLayer = (component as unknown as { markerLayer: Leaflet.LayerGroup }).markerLayer;
    const layers = markerLayer.getLayers() as Leaflet.Marker[];
    expect(layers.length).toBe(1);
    layers[0].openPopup();

    const popup = hostEl.querySelector('.mh-map-popup') as HTMLElement;
    expect(popup).not.toBeNull();
    const counter = popup.querySelector('.mh-map-popup-counter') as HTMLElement;
    const title = popup.querySelector('.mh-map-popup-title') as HTMLElement;
    const prevBtn = popup.querySelector('button[aria-label="Previous entry"]') as HTMLButtonElement;
    const nextBtn = popup.querySelector('button[aria-label="Next entry"]') as HTMLButtonElement;
    const openBtn = popup.querySelector('.mh-map-popup-btn') as HTMLButtonElement;

    expect(counter.textContent).toBe('1 / 3');
    expect(title.textContent).toBe('photo-1.jpg');
    expect(imageCacheSpy.retain).toHaveBeenCalledWith('/preview/db1/1');

    // Step to item 2 (no preview): releases item 1 URL, hides img, emits entrySelected
    nextBtn.click();
    expect(counter.textContent).toBe('2 / 3');
    expect(title.textContent).toBe('photo-2.jpg');
    expect(imageCacheSpy.release).toHaveBeenCalledWith('/preview/db1/1');
    expect((popup.querySelector('.mh-map-popup-thumb') as HTMLImageElement).style.display).toBe('none');
    expect(selected.map((e) => e.id)).toEqual([2]);

    // Step to item 3 (has preview): retains & loads item 3 preview
    nextBtn.click();
    expect(counter.textContent).toBe('3 / 3');
    expect(title.textContent).toBe('photo-3.jpg');
    expect(imageCacheSpy.retain).toHaveBeenCalledWith('/preview/db1/3');
    expect((popup.querySelector('.mh-map-popup-thumb') as HTMLImageElement).style.display).toBe('block');

    // Open Details emits for currently visible item 3
    openBtn.click();
    expect(opened.map((e) => e.id)).toEqual([3]);

    // Wrap forward to item 1, then backward to item 3
    nextBtn.click();
    expect(counter.textContent).toBe('1 / 3');
    prevBtn.click();
    expect(counter.textContent).toBe('3 / 3');
  });

  it('highlights the stack containing focusEntryId as primary and opens the carousel on it', async () => {
    await waitForMap();

    const m1 = makeMarker(10, 48.137, 11.576);
    const m2 = makeMarker(20, 48.137, 11.576);
    const m3 = makeMarker(30, 48.137, 11.576);
    component.markers = [m1, m2, m3];
    component.focusEntryId = 20;
    component.ngOnChanges({
      markers: new SimpleChange([], component.markers, false),
      focusEntryId: new SimpleChange(null, 20, false),
    });
    fixture.detectChanges();

    const hostEl: HTMLElement = fixture.nativeElement;
    expect(hostEl.querySelector('.mh-pin-primary')).not.toBeNull();
    expect(hostEl.querySelector('.mh-pin-halo')).not.toBeNull();
    expect(hostEl.querySelector('.mh-pin-count')?.textContent).toBe('3');

    const markerLayer = (component as unknown as { markerLayer: Leaflet.LayerGroup }).markerLayer;
    (markerLayer.getLayers()[0] as Leaflet.Marker).openPopup();

    const counter = hostEl.querySelector('.mh-map-popup-counter') as HTMLElement;
    const title = hostEl.querySelector('.mh-map-popup-title') as HTMLElement;
    expect(counter.textContent).toBe('2 / 3');
    expect(title.textContent).toBe('photo-20.jpg');
  });
});
