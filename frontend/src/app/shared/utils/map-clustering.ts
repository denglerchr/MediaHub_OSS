import { CoordinateBoundingBox } from '../../core/models/entry.model';
import { MAX_LAT, MIN_LAT } from './coordinates';

export interface MapPoint<T = unknown> {
  id: number;
  lat: number;
  lng: number;
  data: T;
}

export interface MapCluster<T = unknown> {
  isCluster: boolean;
  lat: number;
  lng: number;
  count: number;
  points: MapPoint<T>[];
  bounds: CoordinateBoundingBox;
}

const MAX_MERCATOR_LAT = 85.05112878;

function normalizeZero(value: number): number {
  return value === 0 ? 0 : value;
}

function toSingleCluster<T>(p: MapPoint<T>): MapCluster<T> {
  return {
    isCluster: false,
    lat: p.lat,
    lng: p.lng,
    count: 1,
    points: [p],
    bounds: { min_lat: p.lat, max_lat: p.lat, min_lng: p.lng, max_lng: p.lng },
  };
}

/**
 * Wraps a longitude angle into the canonical WGS84 range `[-180, 180]`.
 */
export function wrapLongitude(lng: number): number {
  if (!Number.isFinite(lng)) {
    return 0;
  }
  let wrapped = ((((lng + 180) % 360) + 360) % 360) - 180;
  if (wrapped === -180 && lng > 0) {
    wrapped = 180;
  }
  return normalizeZero(wrapped);
}

/**
 * Normalizes a Leaflet viewport bounding box into WGS84 bounds accepted by the
 * backend `in_box` operator, preserving antimeridian crossings (`min_lng > max_lng`).
 */
export function normalizeBoundingBox(
  south: number,
  north: number,
  west: number,
  east: number,
): CoordinateBoundingBox {
  const minLat = Math.max(MIN_LAT, Math.min(MAX_LAT, Math.min(south, north)));
  const maxLat = Math.max(MIN_LAT, Math.min(MAX_LAT, Math.max(south, north)));
  const span = Math.abs(east - west);
  if (span >= 360) {
    return { min_lat: minLat, max_lat: maxLat, min_lng: -180, max_lng: 180 };
  }
  const minLng = wrapLongitude(west);
  const maxLng = wrapLongitude(east);
  return {
    min_lat: roundCoord(minLat),
    max_lat: roundCoord(maxLat),
    min_lng: roundCoord(minLng),
    max_lng: roundCoord(maxLng),
  };
}

function roundCoord(value: number): number {
  return normalizeZero(Math.round(value * 1_000_000) / 1_000_000);
}

/**
 * Deterministic grid-based zoom clustering using Web Mercator world pixel coordinates.
 * Fast, dependency-free, and keeps dense markers clean at every zoom level.
 */
export function clusterMapPoints<T>(
  points: readonly MapPoint<T>[],
  zoom: number,
  cellSizePx = 56,
): MapCluster<T>[] {
  if (points.length === 0) {
    return [];
  }
  if (zoom >= 17 || points.length === 1) {
    return points.map((p) => toSingleCluster(p));
  }

  const worldSize = 256 * Math.pow(2, zoom);
  const buckets = new Map<string, MapPoint<T>[]>();

  for (const p of points) {
    const x = ((p.lng + 180) / 360) * worldSize;
    const clampedLat = Math.max(-MAX_MERCATOR_LAT, Math.min(MAX_MERCATOR_LAT, p.lat));
    const latRad = (clampedLat * Math.PI) / 180;
    const y =
      ((1 - Math.log(Math.tan(latRad) + 1 / Math.cos(latRad)) / Math.PI) / 2) * worldSize;
    const cellX = Math.floor(x / cellSizePx);
    const cellY = Math.floor(y / cellSizePx);
    const key = `${cellX}:${cellY}`;
    const list = buckets.get(key);
    if (list) {
      list.push(p);
    } else {
      buckets.set(key, [p]);
    }
  }

  const clusters: MapCluster<T>[] = [];
  for (const group of buckets.values()) {
    let sumLat = 0;
    let sumLng = 0;
    let minLat = 90;
    let maxLat = -90;
    let minLng = 180;
    let maxLng = -180;
    for (const p of group) {
      sumLat += p.lat;
      sumLng += p.lng;
      if (p.lat < minLat) minLat = p.lat;
      if (p.lat > maxLat) maxLat = p.lat;
      if (p.lng < minLng) minLng = p.lng;
      if (p.lng > maxLng) maxLng = p.lng;
    }
    clusters.push({
      isCluster: group.length > 1,
      lat: sumLat / group.length,
      lng: sumLng / group.length,
      count: group.length,
      points: group,
      bounds: { min_lat: minLat, max_lat: maxLat, min_lng: minLng, max_lng: maxLng },
    });
  }
  return clusters;
}
