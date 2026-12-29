import { UserPreferencesService } from './user-preferences.service';

describe('UserPreferencesService', () => {
  const STORAGE_KEY = 'mediahub_prefs_v1';

  beforeEach(() => {
    localStorage.clear();
  });

  it('returns safe defaults when storage is empty or corrupted', () => {
    const svc = new UserPreferencesService();
    expect(svc.getViewMode()).toBe('grid');
    expect(svc.getImagesPerPage()).toBe(200);
    expect(svc.getFullscreenPrefs('db1').mode).toBe('slideshow');

    localStorage.setItem(STORAGE_KEY, '{not-json');
    const svc2 = new UserPreferencesService();
    expect(svc2.getViewMode()).toBe('grid');
    expect(svc2.getImagesPerPage()).toBe(200);
  });

  it('persists viewMode and clamps imagesPerPage', () => {
    const svc = new UserPreferencesService();
    svc.setViewMode('map');
    svc.setImagesPerPage(5000);

    const reloaded = new UserPreferencesService();
    expect(reloaded.getViewMode()).toBe('map');
    expect(reloaded.getImagesPerPage()).toBe(999);
  });

  it('persists per-DB fullscreen prefs and prunes deleted custom fields', () => {
    const svc = new UserPreferencesService();
    svc.setFullscreenPrefs('db1', {
      mode: 'manual',
      source: 'filtered',
      delaySeconds: 10,
      entryLimit: 100,
      shuffle: true,
      repeat: false,
      overlayVisibility: 'hud',
      overlayFields: ['std:filename', 'custom:artist', 'custom:removed'],
    });

    const reloaded = new UserPreferencesService();
    const prefs = reloaded.getFullscreenPrefs('db1', [
      { id: 1, name: 'artist', type: 'TEXT' },
    ]);
    expect(prefs.mode).toBe('manual');
    expect(prefs.source).toBe('filtered');
    expect(prefs.overlayVisibility).toBe('hud');
    expect(prefs.overlayFields).toEqual(['std:filename', 'custom:artist']);
  });
});
