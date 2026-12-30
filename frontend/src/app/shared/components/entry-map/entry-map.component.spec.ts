import { HttpClient } from '@angular/common/http';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import type * as Leaflet from 'leaflet';
import { of } from 'rxjs';
import { EntryService } from '../../../core/services/entry.service';
import { ImageCacheService } from '../../../core/services/image-cache.service';
import { EntryMapComponent } from './entry-map.component';

describe('EntryMapComponent', () => {
  let fixture: ComponentFixture<EntryMapComponent>;
  let component: EntryMapComponent;

  beforeEach(async () => {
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
          useValue: {
            retain: () => undefined,
            release: () => undefined,
            getBlobUrl: () => of('blob:test'),
          },
        },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(EntryMapComponent);
    component = fixture.componentInstance;
    component.height = '300px';
    fixture.detectChanges();
  });

  afterEach(() => {
    fixture.destroy();
  });

  it('zooms cleanly after detaching and re-attaching the OSM layer', async () => {
    // Wait for async Leaflet import and map initialization.
    await new Promise<void>((resolve) => setTimeout(resolve, 50));
    const map = (component as unknown as { map: Leaflet.Map | null }).map;
    expect(map).not.toBeNull();
    if (!map) return;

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
});
