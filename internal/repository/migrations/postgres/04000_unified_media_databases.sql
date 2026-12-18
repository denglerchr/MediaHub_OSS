-- Migration: Unified Multi-Media Databases (v4.0)
-- Description:
--   1. Rejects upgrade if any database has a custom field named 'media_type'.
--   2. Rebuilds/alters each existing entries_<id> table to the unified schema with
--      media_type SMALLINT (1=image, 2=audio, 3=video, 4=generic), nullable media columns,
--      and composite index idx_entries_<id>_media_type_time ON (media_type, timestamp).
--   3. Replaces databases.{content_type, create_preview, auto_conversion} with 10 explicit
--      typed per-media-type configuration columns and migrates existing database configs.

-- +goose Up
-- +goose StatementBegin
DO $$
DECLARE
    collision_count INTEGER;
    db_rec RECORD;
    entries_table TEXT;
    mt_code SMALLINT;
    norm_conv TEXT;
BEGIN
    SELECT COUNT(*) INTO collision_count
    FROM database_custom_fields
    WHERE LOWER(TRIM(name)) IN ('media_type', 'width', 'height', 'duration', 'channels');

    IF collision_count > 0 THEN
        RAISE EXCEPTION 'cannot migrate to unified schema: % database(s) have a custom field named media_type/width/height/duration/channels, which are reserved standard columns; please rename or remove them before upgrading', collision_count;
    END IF;

    ALTER TABLE databases
        ADD COLUMN IF NOT EXISTS image_allowed BOOLEAN NOT NULL DEFAULT TRUE,
        ADD COLUMN IF NOT EXISTS image_create_preview BOOLEAN NOT NULL DEFAULT TRUE,
        ADD COLUMN IF NOT EXISTS image_auto_conversion VARCHAR(32) NOT NULL DEFAULT '',
        ADD COLUMN IF NOT EXISTS audio_allowed BOOLEAN NOT NULL DEFAULT TRUE,
        ADD COLUMN IF NOT EXISTS audio_create_preview BOOLEAN NOT NULL DEFAULT TRUE,
        ADD COLUMN IF NOT EXISTS audio_auto_conversion VARCHAR(32) NOT NULL DEFAULT '',
        ADD COLUMN IF NOT EXISTS video_allowed BOOLEAN NOT NULL DEFAULT TRUE,
        ADD COLUMN IF NOT EXISTS video_create_preview BOOLEAN NOT NULL DEFAULT TRUE,
        ADD COLUMN IF NOT EXISTS video_auto_conversion VARCHAR(32) NOT NULL DEFAULT '',
        ADD COLUMN IF NOT EXISTS generic_allowed BOOLEAN NOT NULL DEFAULT TRUE;

    FOR db_rec IN SELECT id, content_type, create_preview, auto_conversion FROM databases LOOP
        norm_conv := BTRIM(COALESCE(db_rec.auto_conversion, ''));
        IF LOWER(norm_conv) = 'none' THEN
            norm_conv := '';
        END IF;

        CASE LOWER(BTRIM(db_rec.content_type))
            WHEN 'image' THEN
                mt_code := 1;
                UPDATE databases SET
                    image_allowed = TRUE, image_create_preview = db_rec.create_preview, image_auto_conversion = norm_conv,
                    audio_allowed = FALSE, audio_create_preview = FALSE, audio_auto_conversion = '',
                    video_allowed = FALSE, video_create_preview = FALSE, video_auto_conversion = '',
                    generic_allowed = FALSE
                WHERE id = db_rec.id;
            WHEN 'audio' THEN
                mt_code := 2;
                UPDATE databases SET
                    image_allowed = FALSE, image_create_preview = FALSE, image_auto_conversion = '',
                    audio_allowed = TRUE, audio_create_preview = db_rec.create_preview, audio_auto_conversion = norm_conv,
                    video_allowed = FALSE, video_create_preview = FALSE, video_auto_conversion = '',
                    generic_allowed = FALSE
                WHERE id = db_rec.id;
            WHEN 'video' THEN
                mt_code := 3;
                UPDATE databases SET
                    image_allowed = FALSE, image_create_preview = FALSE, image_auto_conversion = '',
                    audio_allowed = FALSE, audio_create_preview = FALSE, audio_auto_conversion = '',
                    video_allowed = TRUE, video_create_preview = db_rec.create_preview, video_auto_conversion = norm_conv,
                    generic_allowed = FALSE
                WHERE id = db_rec.id;
            WHEN 'file' THEN
                mt_code := 4;
                UPDATE databases SET
                    image_allowed = FALSE, image_create_preview = FALSE, image_auto_conversion = '',
                    audio_allowed = FALSE, audio_create_preview = FALSE, audio_auto_conversion = '',
                    video_allowed = FALSE, video_create_preview = FALSE, video_auto_conversion = '',
                    generic_allowed = TRUE
                WHERE id = db_rec.id;
            ELSE
                RAISE EXCEPTION 'unsupported legacy content_type % for database %', db_rec.content_type, db_rec.id;
        END CASE;

        entries_table := 'entries_' || db_rec.id;
        IF to_regclass(format('%I', entries_table)) IS NOT NULL THEN
            EXECUTE format(
                'ALTER TABLE %I ADD COLUMN IF NOT EXISTS media_type SMALLINT NOT NULL DEFAULT %s CHECK (media_type IN (1, 2, 3, 4))',
                entries_table, mt_code
            );
            EXECUTE format('ALTER TABLE %I ALTER COLUMN media_type DROP DEFAULT', entries_table);

            EXECUTE format(
                'ALTER TABLE %I ADD COLUMN IF NOT EXISTS width INTEGER, ADD COLUMN IF NOT EXISTS height INTEGER, ADD COLUMN IF NOT EXISTS duration DOUBLE PRECISION, ADD COLUMN IF NOT EXISTS channels SMALLINT',
                entries_table
            );

            EXECUTE format(
                'ALTER TABLE %I ALTER COLUMN width DROP NOT NULL, ALTER COLUMN height DROP NOT NULL, ALTER COLUMN duration DROP NOT NULL, ALTER COLUMN channels DROP NOT NULL',
                entries_table
            );

            EXECUTE format(
                'CREATE INDEX IF NOT EXISTS %I ON %I (media_type, timestamp)',
                'idx_entries_' || db_rec.id || '_media_type_time',
                entries_table
            );
        END IF;
    END LOOP;

    ALTER TABLE databases
        DROP COLUMN IF EXISTS content_type,
        DROP COLUMN IF EXISTS create_preview,
        DROP COLUMN IF EXISTS auto_conversion;
END $$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$
DECLARE
    db_count INTEGER;
BEGIN
    SELECT COUNT(*) INTO db_count FROM databases;
    IF db_count > 0 THEN
        RAISE EXCEPTION 'irreversible migration: 04000 cannot be downgraded while % database(s) exist', db_count;
    END IF;

    ALTER TABLE databases
        ADD COLUMN IF NOT EXISTS content_type VARCHAR(32) NOT NULL DEFAULT 'image',
        ADD COLUMN IF NOT EXISTS create_preview BOOLEAN NOT NULL DEFAULT FALSE,
        ADD COLUMN IF NOT EXISTS auto_conversion VARCHAR(32) NOT NULL DEFAULT 'none',
        DROP COLUMN IF EXISTS image_allowed,
        DROP COLUMN IF EXISTS image_create_preview,
        DROP COLUMN IF EXISTS image_auto_conversion,
        DROP COLUMN IF EXISTS audio_allowed,
        DROP COLUMN IF EXISTS audio_create_preview,
        DROP COLUMN IF EXISTS audio_auto_conversion,
        DROP COLUMN IF EXISTS video_allowed,
        DROP COLUMN IF EXISTS video_create_preview,
        DROP COLUMN IF EXISTS video_auto_conversion,
        DROP COLUMN IF EXISTS generic_allowed;
END $$;
-- +goose StatementEnd
