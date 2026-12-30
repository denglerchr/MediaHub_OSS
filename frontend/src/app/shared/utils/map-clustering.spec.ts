import { clusterMapPoints, normalizeBoundingBox, wrapLongitude } from './map-clustering';

describe('map-clustering', () => {
  it('wraps longitudes and preserves antimeridian crossing boxes', () => {
    expect(wrapLongitude(190)).toBe(-170);
    expect(wrapLongitude(-190)).toBe(170);

    const antimeridian = normalizeBoundingBox(-10, 10, 170, -170);
    expect(antimeridian).toEqual({
      min_lat: -10,
      max_lat: 10,
      min_lng: 170,
      max_lng: -170,
    });

    const clamped = normalizeBoundingBox(-120, 120, -20, 20);
    expect(clamped.min_lat).toBe(-90);
    expect(clamped.max_lat).toBe(90);

    const fullWorld = normalizeBoundingBox(-10, 10, -200, 200);
    expect(fullWorld.min_lng).toBe(-180);
    expect(fullWorld.max_lng).toBe(180);
  });

  it('clusters nearby points at low zoom and separates them at high zoom', () => {
    const pts = [
      { id: 1, lat: 48.137, lng: 11.576, data: 'a' },
      { id: 2, lat: 48.138, lng: 11.577, data: 'b' },
      { id: 3, lat: 40.712, lng: -74.006, data: 'c' },
    ];

    const low = clusterMapPoints(pts, 3);
    expect(low.length).toBe(2);
    const big = low.find((c) => c.isCluster);
    expect(big?.count).toBe(2);

    const high = clusterMapPoints(pts, 18);
    expect(high.length).toBe(3);
    expect(high.every((c) => !c.isCluster && !c.isStackedPin)).toBeTrue();
  });

  it('marks identical coordinates as a stacked pin at both low and high zoom', () => {
    const pts = [
      { id: 1, lat: 48.137154, lng: 11.576124, data: 'a' },
      { id: 2, lat: 48.137154, lng: 11.576124, data: 'b' },
      { id: 3, lat: 48.137154, lng: 11.576124, data: 'c' },
    ];

    for (const zoom of [5, 12, 18]) {
      const result = clusterMapPoints(pts, zoom);
      expect(result.length).toBe(1);
      expect(result[0].isCluster).toBeTrue();
      expect(result[0].isStackedPin).toBeTrue();
      expect(result[0].count).toBe(3);
    }
  });

  it('resolves very close points from a zoomable cluster to a stacked pin at stackZoom', () => {
    // ~3 m apart at 48°N
    const pts = [
      { id: 1, lat: 48.137, lng: 11.576, data: 'a' },
      { id: 2, lat: 48.137025, lng: 11.576025, data: 'b' },
    ];

    const mid = clusterMapPoints(pts, 12);
    expect(mid.length).toBe(1);
    expect(mid[0].isCluster).toBeTrue();
    expect(mid[0].isStackedPin).toBeFalse();

    const high = clusterMapPoints(pts, 17);
    expect(high.length).toBe(1);
    expect(high[0].isCluster).toBeTrue();
    expect(high[0].isStackedPin).toBeTrue();
    expect(high[0].count).toBe(2);
  });

  it('splits distant + co-located points into a round cluster at low zoom and stacked pin + single at mid zoom', () => {
    const pts = [
      { id: 1, lat: 48.137, lng: 11.576, data: 'a' },
      { id: 2, lat: 48.137, lng: 11.576, data: 'b' },
      { id: 3, lat: 48.15, lng: 11.59, data: 'c' },
    ];

    const low = clusterMapPoints(pts, 5);
    expect(low.length).toBe(1);
    expect(low[0].isCluster).toBeTrue();
    expect(low[0].isStackedPin).toBeFalse();

    const mid = clusterMapPoints(pts, 13);
    expect(mid.length).toBe(2);
    const stacked = mid.find((c) => c.isStackedPin);
    const single = mid.find((c) => !c.isCluster);
    expect(stacked?.count).toBe(2);
    expect(single?.count).toBe(1);
  });

  it('respects a custom stackZoom threshold for offline mode', () => {
    const pts = [
      { id: 1, lat: 48.137, lng: 11.576, data: 'a' },
      { id: 2, lat: 48.1375, lng: 11.5765, data: 'b' },
    ];

    const onlineMid = clusterMapPoints(pts, 7, 56, 17);
    expect(onlineMid.length).toBe(1);
    expect(onlineMid[0].isCluster).toBeTrue();
    expect(onlineMid[0].isStackedPin).toBeFalse();

    const offlineMax = clusterMapPoints(pts, 7, 56, 7);
    expect(offlineMax.length).toBe(1);
    expect(offlineMax[0].isCluster).toBeTrue();
    expect(offlineMax[0].isStackedPin).toBeTrue();
  });
});
