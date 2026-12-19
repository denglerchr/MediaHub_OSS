export type CustomFieldType = 'TEXT' | 'INTEGER' | 'REAL' | 'BOOLEAN' | 'COORDINATE';

export interface CustomField {
  id?: number;
  name: string;
  type: CustomFieldType;
  is_indexed?: boolean;
}

export interface Housekeeping {
  interval: string;
  disk_space: string;
  max_age: string;
}

export interface Stats {
  entry_count: number;
  total_disk_space_bytes: number;
  /** FE-040: the queue depth the API returns (databasehandler/models.go). */
  queued_count: number;
}

export interface MediaTypeConfig {
  allowed: boolean;
  create_preview: boolean;
  auto_conversion: string;
}

export interface DatabaseConfig {
  image: MediaTypeConfig;
  audio: MediaTypeConfig;
  video: MediaTypeConfig;
  generic: Pick<MediaTypeConfig, 'allowed'>;
}

export interface DatabaseConfigPatch {
  image?: Partial<MediaTypeConfig>;
  audio?: Partial<MediaTypeConfig>;
  video?: Partial<MediaTypeConfig>;
  generic?: { allowed?: boolean };
}

function normalizeMediaTypeConfig(raw?: Partial<MediaTypeConfig>): MediaTypeConfig {
  return {
    allowed: raw?.allowed ?? true,
    create_preview: raw?.create_preview ?? true,
    auto_conversion: raw?.auto_conversion ?? '',
  };
}

export function normalizeDatabaseConfig(raw?: DatabaseConfigPatch | null): DatabaseConfig {
  return {
    image: normalizeMediaTypeConfig(raw?.image),
    audio: normalizeMediaTypeConfig(raw?.audio),
    video: normalizeMediaTypeConfig(raw?.video),
    generic: { allowed: raw?.generic?.allowed ?? true },
  };
}

export const createDefaultDatabaseConfig = (
  overrides?: DatabaseConfigPatch | null,
): DatabaseConfig => normalizeDatabaseConfig(overrides);

export interface Database {
  id: string;
  name: string;
  n_max_queued: number;
  config: DatabaseConfig;
  housekeeping: Housekeeping;
  custom_fields: CustomField[];
  stats?: Stats;
}

export interface HousekeepingReport {
  database_id: string;
  database_name: string;
  entries_deleted: number;
  space_freed_bytes: number;
  message: string;
}
