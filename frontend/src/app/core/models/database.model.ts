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

export interface GenericMediaConfig {
  allowed: boolean;
}

export interface DatabaseConfig {
  image: MediaTypeConfig;
  audio: MediaTypeConfig;
  video: MediaTypeConfig;
  generic: GenericMediaConfig;
}

export function createDefaultDatabaseConfig(): DatabaseConfig {
  return {
    image: { allowed: true, create_preview: true, auto_conversion: '' },
    audio: { allowed: true, create_preview: true, auto_conversion: '' },
    video: { allowed: true, create_preview: true, auto_conversion: '' },
    generic: { allowed: true },
  };
}

export function normalizeDatabaseConfig(raw?: Partial<DatabaseConfig> | null): DatabaseConfig {
  const def = createDefaultDatabaseConfig();
  return {
    image: {
      allowed: raw?.image?.allowed ?? def.image.allowed,
      create_preview: raw?.image?.create_preview ?? def.image.create_preview,
      auto_conversion: raw?.image?.auto_conversion ?? def.image.auto_conversion,
    },
    audio: {
      allowed: raw?.audio?.allowed ?? def.audio.allowed,
      create_preview: raw?.audio?.create_preview ?? def.audio.create_preview,
      auto_conversion: raw?.audio?.auto_conversion ?? def.audio.auto_conversion,
    },
    video: {
      allowed: raw?.video?.allowed ?? def.video.allowed,
      create_preview: raw?.video?.create_preview ?? def.video.create_preview,
      auto_conversion: raw?.video?.auto_conversion ?? def.video.auto_conversion,
    },
    generic: {
      allowed: raw?.generic?.allowed ?? def.generic.allowed,
    },
  };
}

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
