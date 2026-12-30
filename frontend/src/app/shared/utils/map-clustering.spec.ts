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
    expect(high.every((c) => !c.isCluster)).toBeTrue();
  });
});
