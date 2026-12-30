// frontend/src/app/components/fullscreen-player/fullscreen-player.component.spec.ts
// Regression specs for FE-011/N-D1 (token expiry mid-presentation): the media URL
// regeneration after a media element error must force an access-token refresh
// first — the failing Range request carried the *expired* token and its 401 never
// reaches the interceptor, so nothing else has refreshed it.
import { ComponentFixture, TestBed, discardPeriodicTasks, fakeAsync, tick } from '@angular/core/testing';
import { of, throwError } from 'rxjs';
import { FullscreenPlayerComponent } from './fullscreen-player.component';
import { FullscreenSettings } from '../fullscreen-settings-modal/fullscreen-settings-modal.component';
import { EntryService } from '../../../core/services/entry.service';
import { AuthService } from '../../../core/services/auth.service';
import { NotificationService } from '../../../core/services/notification.service';
import { Entry, MediaType } from '../../../core/models';

describe('FullscreenPlayerComponent — FE-011/N-D1 media URL regeneration', () => {
  let fixture: ComponentFixture<FullscreenPlayerComponent>;
  let component: FullscreenPlayerComponent;
  let getEntryFileUrlSpy: jasmine.Spy;
  let getEntryFileBlobSpy: jasmine.Spy;
  let forceAccessTokenRefreshSpy: jasmine.Spy;
  let notificationService: jasmine.SpyObj<NotificationService>;

  const settings: FullscreenSettings = {
    mode: 'slideshow',
    source: 'live',
    delaySeconds: 3,
    entryLimit: 10,
    shuffle: false,
    repeat: false,
    overlayVisibility: 'always',
    overlayFields: [],
  };

  const makeEntry = (id: number): Entry =>
    ({
      id,
      timestamp: 1000,
      status: 'ready',
      mime_type: 'audio/mpeg',
      filename: 'song.mp3',
    }) as Entry;

  beforeEach(async () => {
    getEntryFileUrlSpy = jasmine
      .createSpy('getEntryFileUrl')
      .and.returnValue('/api/database/db1/entry/7/file');
    getEntryFileBlobSpy = jasmine
      .createSpy('getEntryFileBlob')
      .and.returnValue(of(new Blob(['img'], { type: 'image/jpeg' })));
    forceAccessTokenRefreshSpy = jasmine
      .createSpy('forceAccessTokenRefresh')
      .and.returnValue(of(undefined));
    notificationService = jasmine.createSpyObj('NotificationService', [
      'showError',
      'showSuccess',
      'showInfo',
    ]);

    await TestBed.configureTestingModule({
      imports: [FullscreenPlayerComponent],
      providers: [
        {
          provide: EntryService,
          useValue: {
            getEntryFileUrl: getEntryFileUrlSpy,
            getEntryFileBlob: getEntryFileBlobSpy,
            searchEntries: () => of([]),
          },
        },
        { provide: AuthService, useValue: { forceAccessTokenRefresh: forceAccessTokenRefreshSpy } },
        { provide: NotificationService, useValue: notificationService },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(FullscreenPlayerComponent);
    component = fixture.componentInstance;
    // The real Fullscreen API rejects without a user gesture and would surface an
    // unrelated toast — keep it out of these specs (the 5 s poll is harmless).
    const internals = component as unknown as { requestNativeFullscreen(): void };
    spyOn(internals, 'requestNativeFullscreen');
    component.settings = settings;
    component.dbId = 'db1';
    component.currentEntry = makeEntry(7);
    component.displayedEntry = makeEntry(7);
    component.mediaUrl = '/api/database/db1/entry/7/file';
  });

  it('FE-011/N-D1: a media error forces a token refresh and retries with the renewed URL', () => {
    let token = 'expired-token';
    getEntryFileUrlSpy.and.callFake(() => `/api/database/db1/entry/7/file?token=${token}`);
    forceAccessTokenRefreshSpy.and.callFake(() => {
      token = 'fresh-token';
      return of(undefined);
    });
    // The URL the failing media element was loaded with (snapshotted token).
    component.mediaUrl = getEntryFileUrlSpy();

    component.onMediaError();

    expect(forceAccessTokenRefreshSpy).toHaveBeenCalled();
    expect(getEntryFileUrlSpy).toHaveBeenCalledTimes(2);
    expect(component.mediaUrl).toContain('token=fresh-token');
    expect(notificationService.showError).not.toHaveBeenCalled();
  });

  it('FE-011: the failure is reported (and not retried) when the refresh yields no new URL', () => {
    component.onMediaError();

    expect(forceAccessTokenRefreshSpy).toHaveBeenCalled();
    expect(notificationService.showError).toHaveBeenCalledTimes(1);
    expect(component.mediaUrl).toBe('/api/database/db1/entry/7/file');
  });

  it('FE-011: the toast appears only after the two real retries are spent', () => {
    let n = 0;
    getEntryFileUrlSpy.and.callFake(() => `/api/database/db1/entry/7/file?token=t${++n}`);
    // The URL the failing media element was loaded with (first generation).
    component.mediaUrl = getEntryFileUrlSpy();

    component.onMediaError();
    component.onMediaError();
    expect(notificationService.showError).not.toHaveBeenCalled();

    component.onMediaError();
    expect(notificationService.showError).toHaveBeenCalledTimes(1);
  });

  it('FE-011: a refresh that completes after the playlist advanced leaves the new entry alone', () => {
    getEntryFileUrlSpy.and.callFake(
      (_dbId: string, entryId: number) => `/api/database/db1/entry/${entryId}/file?token=fresh`,
    );
    forceAccessTokenRefreshSpy.and.callFake(() => {
      // The 5 s poll switched to another entry while the refresh was in flight.
      component.currentEntry = makeEntry(8);
      component.displayedEntry = makeEntry(8);
      component.mediaUrl = '/api/database/db1/entry/8/file?token=fresh';
      return of(undefined);
    });

    component.onMediaError();

    expect(component.mediaUrl).toBe('/api/database/db1/entry/8/file?token=fresh');
    expect(notificationService.showError).not.toHaveBeenCalled();
  });

  it('clears the playlist and stops playback when a poll returns an empty entries array', () => {
    const internals = component as unknown as {
      playlist: Entry[];
      currentIndex: number;
      knownEntryIds: Set<number>;
      handleFetchedEntries(entries: Entry[]): void;
    };

    internals.handleFetchedEntries([makeEntry(7)]);
    expect(internals.playlist.length).toBe(1);
    expect(component.currentEntry?.id).toBe(7);

    internals.handleFetchedEntries([]);

    expect(internals.playlist).toEqual([]);
    expect(internals.knownEntryIds.size).toBe(0);
    expect(component.currentEntry).toBeNull();
    expect(component.mediaUrl).toBeNull();
    expect(internals.currentIndex).toBe(-1);
    expect(component.isLoading).toBeFalse();
  });

  it('closes the player when Escape is pressed even without native fullscreen', () => {
    fixture.detectChanges();
    const exitSpy = spyOn(component.exit, 'emit');

    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));

    expect(exitSpy).toHaveBeenCalledTimes(1);
    expect(component.mediaUrl).toBeNull();
  });

  it('fetches non-streamable images via getEntryFileBlob and revokes blob URLs on release', () => {
    const createSpy = spyOn(URL, 'createObjectURL').and.returnValue('blob:mock-1');
    const revokeSpy = spyOn(URL, 'revokeObjectURL');
    const startTimerSpy = spyOn(
      component as unknown as { startDelayTimer(): void },
      'startDelayTimer',
    );

    const imageEntry = {
      id: 11,
      timestamp: 1000,
      created_at: 1000,
      updated_at: 1000,
      status: 'ready',
      media_type: 'image',
      mime_type: 'image/jpeg',
      filename: 'photo.jpg',
    } as Entry;
    component.currentEntry = imageEntry;

    (component as unknown as { loadMedia(e: Entry): void }).loadMedia(imageEntry);

    expect(getEntryFileBlobSpy).toHaveBeenCalledWith('db1', 11);
    expect(createSpy).toHaveBeenCalled();
    expect(component.mediaUrl).toBe('blob:mock-1');
    expect(startTimerSpy).toHaveBeenCalledTimes(1);

    component.closePlayer();
    expect(revokeSpy).toHaveBeenCalledWith('blob:mock-1');
  });

  it('advances via startDelayTimer when image blob fetch fails', () => {
    getEntryFileBlobSpy.and.returnValue(throwError(() => new Error('401')));
    const startTimerSpy = spyOn(
      component as unknown as { startDelayTimer(): void },
      'startDelayTimer',
    );

    const imageEntry = {
      id: 12,
      timestamp: 1000,
      created_at: 1000,
      updated_at: 1000,
      status: 'ready',
      media_type: 'image',
      mime_type: 'image/jpeg',
      filename: 'photo.jpg',
    } as Entry;
    component.currentEntry = imageEntry;

    (component as unknown as { loadMedia(e: Entry): void }).loadMedia(imageEntry);

    expect(component.mediaUrl).toBeNull();
    expect(startTimerSpy).toHaveBeenCalledTimes(1);
  });

  it('advances via startDelayTimer on fatal onMediaError and restores currentTime on retry', () => {
    const startTimerSpy = spyOn(
      component as unknown as { startDelayTimer(): void },
      'startDelayTimer',
    );

    // Fatal error (same URL after refresh) starts delay timer
    component.onMediaError();
    expect(notificationService.showError).toHaveBeenCalledTimes(1);
    expect(startTimerSpy).toHaveBeenCalledTimes(1);

    // Retry captures currentTime and restores it in onMediaLoadedMetadata
    let token = 't1';
    getEntryFileUrlSpy.and.callFake(() => `/api/database/db1/entry/7/file?token=${token}`);
    component.isLoading = false;
    component.mediaError = false;
    component.mediaUrl = getEntryFileUrlSpy();
    fixture.detectChanges();

    const audioEl = component.mediaElement!.nativeElement;
    let currentTimeVal = 42.5;
    Object.defineProperty(audioEl, 'currentTime', {
      configurable: true,
      get: () => currentTimeVal,
      set: (v: number) => {
        currentTimeVal = v;
      },
    });

    forceAccessTokenRefreshSpy.and.callFake(() => {
      token = 't2';
      return of(undefined);
    });
    component.onMediaError();

    currentTimeVal = 0;
    audioEl.dispatchEvent(new Event('loadedmetadata'));
    expect(currentTimeVal).toBe(42.5);
  });

  it('replays single-item repeat audio/video without waiting for src reload', () => {
    component.settings = { ...settings, repeat: true };
    const internals = component as unknown as {
      playlist: Entry[];
      currentIndex: number;
      playNext(): void;
    };
    const audioEntry = makeEntry(7);
    internals.playlist = [audioEntry];
    internals.currentIndex = 0;
    component.currentEntry = audioEntry;
    component.mediaUrl = '/api/database/db1/entry/7/file';

    const playSpy = jasmine.createSpy('play').and.returnValue(Promise.resolve());
    const fakeMedia = {
      currentTime: 18,
      play: playSpy,
      pause: () => {},
      removeAttribute: () => {},
      load: () => {},
    };
    component.mediaElement = { nativeElement: fakeMedia as unknown as HTMLMediaElement };

    internals.playNext();

    expect(fakeMedia.currentTime).toBe(0);
    expect(playSpy).toHaveBeenCalledTimes(1);
  });

  it('replaces playlist with newest entry in entryLimit=1 without repeat', () => {
    component.settings = { ...settings, entryLimit: 1, repeat: false };
    const internals = component as unknown as {
      playlist: Entry[];
      handleFetchedEntries(entries: Entry[]): void;
    };

    internals.handleFetchedEntries([makeEntry(1)]);
    expect(component.currentEntry?.id).toBe(1);

    internals.handleFetchedEntries([makeEntry(2)]);
    expect(internals.playlist.map((e) => e.id)).toEqual([2]);
    expect(component.currentEntry?.id).toBe(2);
  });

  it('renders empty state message when not loading and currentEntry is null', () => {
    component.isLoading = false;
    component.currentEntry = null;
    component.displayedEntry = null;
    fixture.detectChanges();

    expect(fixture.nativeElement.textContent).toContain('No ready media entries available.');
  });

  it('H8: exits native fullscreen on destroy when document.fullscreenElement matches playerContainer', () => {
    fixture.detectChanges();
    const hadOwn = Object.prototype.hasOwnProperty.call(document, 'fullscreenElement');
    const originalDesc = Object.getOwnPropertyDescriptor(document, 'fullscreenElement');

    try {
      Object.defineProperty(document, 'fullscreenElement', {
        configurable: true,
        get: () => component.playerContainer.nativeElement,
      });
      const exitFullscreenSpy = spyOn(document, 'exitFullscreen').and.returnValue(
        Promise.resolve(),
      );

      fixture.destroy();

      expect(exitFullscreenSpy).toHaveBeenCalledTimes(1);
    } finally {
      if (hadOwn && originalDesc) {
        Object.defineProperty(document, 'fullscreenElement', originalDesc);
      } else {
        delete (document as unknown as { fullscreenElement?: unknown }).fullscreenElement;
      }
    }
  });

  it('reuses the existing blob URL for a single-item repeating image instead of calling loadImageBlob again', () => {
    const createSpy = spyOn(URL, 'createObjectURL').and.returnValue('blob:repeat-img-1');
    const revokeSpy = spyOn(URL, 'revokeObjectURL');
    const startTimerSpy = spyOn(
      component as unknown as { startDelayTimer(): void },
      'startDelayTimer',
    );

    component.settings = { ...settings, repeat: true };
    const imageEntry = {
      id: 21,
      timestamp: 1000,
      created_at: 1000,
      updated_at: 1000,
      status: 'ready',
      media_type: 'image',
      mime_type: 'image/jpeg',
      filename: 'repeat.jpg',
    } as Entry;

    const internals = component as unknown as {
      playlist: Entry[];
      currentIndex: number;
      playNext(): void;
    };
    internals.playlist = [imageEntry];
    internals.currentIndex = -1;
    component.currentEntry = null;
    component.mediaUrl = null;

    internals.playNext();
    expect(getEntryFileBlobSpy).toHaveBeenCalledTimes(1);
    expect(createSpy).toHaveBeenCalledTimes(1);
    expect(component.mediaUrl as string | null).toBe('blob:repeat-img-1');
    expect(startTimerSpy).toHaveBeenCalledTimes(1);

    // Next loop iteration on the single repeating image reuses the blob URL
    internals.playNext();
    expect(getEntryFileBlobSpy).toHaveBeenCalledTimes(1);
    expect(createSpy).toHaveBeenCalledTimes(1);
    expect(revokeSpy).not.toHaveBeenCalled();
    expect(component.mediaUrl as string | null).toBe('blob:repeat-img-1');
    expect(startTimerSpy).toHaveBeenCalledTimes(2);
  });

  it('skips generic entries and switches media type dynamically across mixed playlist entries', () => {
    const startTimerSpy = spyOn(
      component as unknown as { startDelayTimer(): void },
      'startDelayTimer',
    );
    spyOn(URL, 'createObjectURL').and.returnValue('blob:mixed-img');
    const internals = component as unknown as {
      handleFetchedEntries(entries: Entry[]): void;
      playlist: Entry[];
    };

    const imgEntry: Entry = {
      id: 101,
      timestamp: 1000,
      created_at: 1000,
      updated_at: 1000,
      status: 'ready',
      media_type: 'image',
      mime_type: 'image/png',
      filename: 'pic.png',
    };
    const genericEntry: Entry = {
      id: 102,
      timestamp: 1001,
      created_at: 1001,
      updated_at: 1001,
      status: 'ready',
      media_type: 'generic',
      mime_type: 'application/pdf',
      filename: 'doc.pdf',
    };
    const videoEntry: Entry = {
      id: 103,
      timestamp: 1002,
      created_at: 1002,
      updated_at: 1002,
      status: 'ready',
      media_type: 'video',
      mime_type: 'video/mp4',
      filename: 'clip.mp4',
    };

    internals.handleFetchedEntries([genericEntry, imgEntry, videoEntry]);
    expect(internals.playlist.map((e) => e.id)).toEqual([101, 103]);
    expect(component.currentMediaType).toBe(MediaType.Image);
    expect(startTimerSpy).toHaveBeenCalled();
  });

  it('sends server-side ready and non-generic filters, skips non-streamable mkv, bounds repeat playlist, and avoids refetching single non-repeating image', fakeAsync(() => {
    const entryService = TestBed.inject(EntryService);
    const searchSpy = spyOn(entryService, 'searchEntries').and.returnValue(of([]));
    const internals = component as unknown as {
      startPolling(): void;
      handleFetchedEntries(entries: Entry[]): void;
      playlist: Entry[];
      currentIndex: number;
      playNext(): void;
    };

    internals.startPolling();
    tick(0);
    expect(searchSpy).toHaveBeenCalled();
    const payload = searchSpy.calls.mostRecent().args[1];
    expect(payload.filter).toEqual({
      operator: 'and',
      conditions: [
        { field: 'status', operator: '=', value: 'ready' },
        { field: 'media_type', operator: '!=', value: MediaType.Generic },
      ],
    });
    discardPeriodicTasks();

    const startTimerSpy = spyOn(
      component as unknown as { startDelayTimer(): void },
      'startDelayTimer',
    );
    spyOn(URL, 'createObjectURL').and.returnValue('blob:single-img');

    const mkvEntry: Entry = {
      id: 201,
      timestamp: 1000,
      created_at: 1000,
      updated_at: 1000,
      status: 'ready',
      media_type: 'video',
      mime_type: 'video/x-matroska',
      filename: 'clip.mkv',
    };
    const img1: Entry = {
      id: 202,
      timestamp: 1001,
      created_at: 1001,
      updated_at: 1001,
      status: 'ready',
      media_type: 'image',
      mime_type: 'image/jpeg',
      filename: 'a.jpg',
    };
    const img2: Entry = { ...img1, id: 203, timestamp: 1002, filename: 'b.jpg' };
    const img3: Entry = { ...img1, id: 204, timestamp: 1003, filename: 'c.jpg' };

    component.settings = { ...settings, entryLimit: 2, repeat: true };
    internals.handleFetchedEntries([mkvEntry, img1, img2]);
    expect(internals.playlist.map((e) => e.id)).toEqual([202, 203]);

    internals.handleFetchedEntries([img2, img3]);
    expect(internals.playlist.length).toBe(2);
    expect(internals.playlist.map((e) => e.id)).toContain(204);

    // Single non-repeating image keeps its current slide without re-fetching blob
    component.settings = { ...settings, entryLimit: 1, repeat: false };
    internals.playlist = [img1];
    internals.currentIndex = 0;
    component.currentEntry = img1;
    component.mediaUrl = 'blob:single-img';
    getEntryFileBlobSpy.calls.reset();
    startTimerSpy.calls.reset();

    internals.playNext();
    expect(getEntryFileBlobSpy).not.toHaveBeenCalled();
    expect(component.mediaUrl as string | null).toBe('blob:single-img');
    expect(startTimerSpy).not.toHaveBeenCalled();
  }));

  it('v4.1: manual mode never auto-advances, overlay omits empty fields, I cycles visibility, and HUD auto-hides', fakeAsync(() => {
    const entry: Entry = {
      id: 301,
      timestamp: 1700000000000,
      created_at: 1700000000000,
      updated_at: 1700000000000,
      status: 'ready',
      media_type: 'image',
      mime_type: 'image/jpeg',
      filename: 'sunset.jpg',
      media_fields: { width: 1920, height: 1080 },
      custom_fields: { artist: 'Alice', emptyField: '' },
    };
    component.settings = {
      mode: 'manual',
      source: 'filtered',
      delaySeconds: 1,
      entryLimit: 50,
      shuffle: false,
      repeat: false,
      overlayVisibility: 'always',
      overlayFields: ['std:filename', 'media:dimensions', 'media:duration', 'custom:artist', 'custom:emptyField'],
      startEntryId: 301,
      initialEntries: [entry],
    };
    component.customFields = [
      { id: 1, name: 'artist', type: 'TEXT' },
      { id: 2, name: 'emptyField', type: 'TEXT' },
    ];

    component.ngOnInit();
    tick(5000);

    expect(component.currentEntry?.id).toBe(301);
    expect(component.overlayRows.map((r) => r.label)).toEqual(['Filename', 'Dimensions', 'artist']);
    expect(component.isHudVisible).toBeFalse(); // idle auto-hide fired after 2.5s

    // Single click/press hides overlay in 'always' mode and restores it in one press
    component.toggleOverlayVisibility();
    expect(component.overlayVisibility).toBe('off');
    expect(component.showOverlay).toBeFalse();
    expect(component.isHudVisible).toBeTrue();

    component.toggleOverlayVisibility();
    expect(component.overlayVisibility).toBe('always');
    expect(component.showOverlay).toBeTrue();

    // Starting in 'hud' mode with HUD visible: 1st toggle hides, 2nd restores 'hud'
    component.settings = { ...component.settings, overlayVisibility: 'hud' };
    component.ngOnInit();
    expect(component.overlayVisibility).toBe('hud');
    expect(component.showOverlay).toBeTrue();

    component.toggleOverlayVisibility();
    expect(component.overlayVisibility).toBe('off');
    expect(component.showOverlay).toBeFalse();

    component.toggleOverlayVisibility();
    expect(component.overlayVisibility).toBe('hud');
    expect(component.showOverlay).toBeTrue();
    discardPeriodicTasks();
  }));

  it('reveals hidden HUD on background tap and ignores stepPrev at index 0 when repeat is false', () => {
    const entry = {
      id: 401,
      filename: 'first.jpg',
      media_type: 'image',
      mime_type: 'image/jpeg',
      status: 'ready',
      timestamp: 1700000000000,
      created_at: 1700000000000,
      updated_at: 1700000000000,
    } as Entry;
    component.settings = {
      mode: 'manual',
      source: 'filtered',
      delaySeconds: 10,
      entryLimit: 5,
      shuffle: false,
      repeat: false,
      overlayVisibility: 'always',
      overlayFields: [],
      initialEntries: [entry],
    };
    component.ngOnInit();

    const showSpy = spyOn(
      component as unknown as { showCurrentIndex: () => void },
      'showCurrentIndex',
    );
    component.stepPrev();
    expect(showSpy).not.toHaveBeenCalled();

    // Tap background when HUD is hidden -> reveals HUD cleanly.
    (component as unknown as { hud: { isVisible: boolean } }).hud.isVisible = false;
    component.onBackgroundPointerDown({ clientX: 100, clientY: 100, isPrimary: true } as PointerEvent);
    component.onBackgroundTap({ clientX: 100, clientY: 100, target: document.createElement('div') } as unknown as MouseEvent);
    expect(component.isHudVisible).toBeTrue();
  });

  it('handles touch tap, mouse move, sticky touch pointerenter, and video tap properly', fakeAsync(() => {
    fixture.detectChanges();
    const wrapper: HTMLElement = component.playerContainer.nativeElement;
    const hud = fixture.nativeElement.querySelector('.hud-top-right') as HTMLElement;

    // Auto-hide after 2.5s
    tick(2500);
    expect(component.isHudVisible).toBeFalse();

    // Simulated mobile touch tap: pointerdown(touch) -> synthetic mousemove -> pointermove(touch) -> click
    wrapper.dispatchEvent(new PointerEvent('pointerdown', { pointerType: 'touch', clientX: 150, clientY: 200, isPrimary: true, bubbles: true }));
    wrapper.dispatchEvent(new MouseEvent('mousemove', { clientX: 150, clientY: 200, bubbles: true }));
    wrapper.dispatchEvent(new PointerEvent('pointermove', { pointerType: 'touch', clientX: 150, clientY: 200, isPrimary: true, bubbles: true }));
    wrapper.dispatchEvent(new MouseEvent('click', { clientX: 150, clientY: 200, bubbles: true }));
    expect(component.isHudVisible).toBeTrue();

    // Second touch tap hides HUD again
    wrapper.dispatchEvent(new PointerEvent('pointerdown', { pointerType: 'touch', clientX: 150, clientY: 200, isPrimary: true, bubbles: true }));
    wrapper.dispatchEvent(new MouseEvent('mousemove', { clientX: 150, clientY: 200, bubbles: true }));
    wrapper.dispatchEvent(new PointerEvent('pointermove', { pointerType: 'touch', clientX: 150, clientY: 200, isPrimary: true, bubbles: true }));
    wrapper.dispatchEvent(new MouseEvent('click', { clientX: 150, clientY: 200, bubbles: true }));
    expect(component.isHudVisible).toBeFalse();

    // Mouse pointermove reveals hidden HUD
    wrapper.dispatchEvent(new PointerEvent('pointermove', { pointerType: 'mouse', clientX: 10, clientY: 10, bubbles: true }));
    expect(component.isHudVisible).toBeTrue();

    // Touch pointerenter on HUD does NOT lock auto-hide
    hud.dispatchEvent(new PointerEvent('pointerenter', { pointerType: 'touch', bubbles: false }));
    tick(2500);
    expect(component.isHudVisible).toBeFalse();

    // Mouse pointerenter on HUD DOES keep HUD visible until pointerleave
    wrapper.dispatchEvent(new PointerEvent('pointermove', { pointerType: 'mouse', clientX: 10, clientY: 10, bubbles: true }));
    hud.dispatchEvent(new PointerEvent('pointerenter', { pointerType: 'mouse', bubbles: false }));
    tick(5000);
    expect(component.isHudVisible).toBeTrue();
    hud.dispatchEvent(new PointerEvent('pointerleave', { pointerType: 'mouse', bubbles: false }));
    tick(2500);
    expect(component.isHudVisible).toBeFalse();

    // Tapping a <video> reveals hidden HUD and keeps it visible if tapped again
    const videoEl = document.createElement('video');
    component.onBackgroundPointerDown({ clientX: 100, clientY: 100, isPrimary: true } as PointerEvent);
    component.onBackgroundTap({ clientX: 100, clientY: 100, target: videoEl } as unknown as MouseEvent);
    expect(component.isHudVisible).toBeTrue();
    component.onBackgroundPointerDown({ clientX: 100, clientY: 100, isPrimary: true } as PointerEvent);
    component.onBackgroundTap({ clientX: 100, clientY: 100, target: videoEl } as unknown as MouseEvent);
    expect(component.isHudVisible).toBeTrue();

    discardPeriodicTasks();
  }));
});
