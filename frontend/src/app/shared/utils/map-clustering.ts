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
  isStackedPin: boolean;
  lat: number;
  lng: number;
  count: number;
  points: MapPoint<T>[];
  bounds: CoordinateBoundingBox;
}

const MAX_MERCATOR_LAT = 85.05112878;
const COLOCATED_EPSILON_DEG = 1e-5; // ~1.1 m at the equator
const DEFAULT_STACK_ZOOM = 17;
const STACK_MERGE_RADIUS_PX = 28;
const STACK_GRID_CELL_PX = 32;

function normalizeZero(value: number): number {
  return value === 0 ? 0 : value;
}

function projectToWorldPx(lat: number, lng: number, worldSize: number): { x: number; y: number } {
  const x = ((lng + 180) / 360) * worldSize;
  const clampedLat = Math.max(-MAX_MERCATOR_LAT, Math.min(MAX_MERCATOR_LAT, lat));
  const latRad = (clampedLat * Math.PI) / 180;
  const y =
    ((1 - Math.log(Math.tan(latRad) + 1 / Math.cos(latRad)) / Math.PI) / 2) * worldSize;
  return { x, y };
}

function toSingleCluster<T>(p: MapPoint<T>): MapCluster<T> {
  return {
    isCluster: false,
    isStackedPin: false,
    lat: p.lat,
    lng: p.lng,
    count: 1,
    points: [p],
    bounds: { min_lat: p.lat, max_lat: p.lat, min_lng: p.lng, max_lng: p.lng },
  };
}

function buildCluster<T>(group: MapPoint<T>[], forceStacked: boolean): MapCluster<T> {
  if (group.length === 1) {
    return toSingleCluster(group[0]);
  }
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
  const isCoLocated =
    maxLat - minLat <= COLOCATED_EPSILON_DEG && maxLng - minLng <= COLOCATED_EPSILON_DEG;
  return {
    isCluster: true,
    isStackedPin: forceStacked || isCoLocated,
    lat: sumLat / group.length,
    lng: sumLng / group.length,
    count: group.length,
    points: group,
    bounds: { min_lat: minLat, max_lat: maxLat, min_lng: minLng, max_lng: maxLng },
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
  stackZoom = DEFAULT_STACK_ZOOM,
): MapCluster<T>[] {
  if (points.length === 0) {
    return [];
  }
  if (points.length === 1) {
    return [toSingleCluster(points[0])];
  }

  const worldSize = 256 * Math.pow(2, zoom);

  if (zoom >= stackZoom) {
    interface StackBucket {
      sumX: number;
      sumY: number;
      cellKey: string;
      points: MapPoint<T>[];
    }
    const stacks: StackBucket[] = [];
    const grid = new Map<string, number[]>();

    for (const p of points) {
      const { x, y } = projectToWorldPx(p.lat, p.lng, worldSize);
      const cellX = Math.floor(x / STACK_GRID_CELL_PX);
      const cellY = Math.floor(y / STACK_GRID_CELL_PX);

      let matchedIdx = -1;
      let bestDist = STACK_MERGE_RADIUS_PX;

      for (let dx = -1; dx <= 1; dx++) {
        for (let dy = -1; dy <= 1; dy++) {
          const candidates = grid.get(`${cellX + dx}:${cellY + dy}`);
          if (!candidates) {
            continue;
          }
          for (const idx of candidates) {
            const stack = stacks[idx];
            const cx = stack.sumX / stack.points.length;
            const cy = stack.sumY / stack.points.length;
            const dist = Math.hypot(x - cx, y - cy);
            if (dist <= bestDist) {
              bestDist = dist;
              matchedIdx = idx;
            }
          }
        }
      }

      if (matchedIdx !== -1) {
        const stack = stacks[matchedIdx];
        stack.sumX += x;
        stack.sumY += y;
        stack.points.push(p);
        const newCellX = Math.floor(stack.sumX / stack.points.length / STACK_GRID_CELL_PX);
        const newCellY = Math.floor(stack.sumY / stack.points.length / STACK_GRID_CELL_PX);
        const newKey = `${newCellX}:${newCellY}`;
        if (newKey !== stack.cellKey) {
          const oldList = grid.get(stack.cellKey);
          if (oldList) {
            const pos = oldList.indexOf(matchedIdx);
            if (pos !== -1) oldList.splice(pos, 1);
          }
          stack.cellKey = newKey;
          const nextList = grid.get(newKey);
          if (nextList) nextList.push(matchedIdx);
          else grid.set(newKey, [matchedIdx]);
        }
      } else {
        const key = `${cellX}:${cellY}`;
        const idx = stacks.length;
        stacks.push({ sumX: x, sumY: y, cellKey: key, points: [p] });
        const list = grid.get(key);
        if (list) list.push(idx);
        else grid.set(key, [idx]);
      }
    }

    return stacks.map((s) => buildCluster(s.points, s.points.length > 1));
  }

  const buckets = new Map<string, MapPoint<T>[]>();
  for (const p of points) {
    const { x, y } = projectToWorldPx(p.lat, p.lng, worldSize);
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
    clusters.push(buildCluster(group, false));
  }
  return clusters;
}
