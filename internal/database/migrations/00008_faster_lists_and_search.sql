-- +goose Up
CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- +goose StatementBegin
CREATE FUNCTION stored_search_text(value text) RETURNS text
LANGUAGE sql IMMUTABLE PARALLEL SAFE
AS $$ SELECT lower(public.unaccent('public.unaccent'::regdictionary, value)) $$;
-- +goose StatementEnd

ALTER TABLE releases ADD COLUMN title_search text NOT NULL GENERATED ALWAYS AS (stored_search_text(title)) STORED;
ALTER TABLE release_artists ADD COLUMN name_search text NOT NULL GENERATED ALWAYS AS (stored_search_text(name)) STORED;
ALTER TABLE artists
    ADD COLUMN name_search text NOT NULL GENERATED ALWAYS AS (stored_search_text(name)) STORED,
    ADD COLUMN sort_search text NOT NULL GENERATED ALWAYS AS (stored_search_text(coalesce(nullif(sort_name, ''), name))) STORED,
    ADD COLUMN credited boolean NOT NULL DEFAULT false;

UPDATE artists SET credited = true WHERE EXISTS (SELECT 1 FROM release_artists WHERE release_artists.artist_id = artists.id);

CREATE INDEX releases_title_search_idx ON releases USING gin (title_search gin_trgm_ops);
CREATE INDEX release_artists_name_search_idx ON release_artists USING gin (name_search gin_trgm_ops);
CREATE INDEX artists_name_search_idx ON artists USING gin (name_search gin_trgm_ops);

CREATE INDEX releases_newest_idx ON releases ((release_date::text) COLLATE "C" DESC NULLS LAST, id DESC);
CREATE INDEX releases_title_idx ON releases (title_search, id DESC);
CREATE INDEX releases_created_idx ON releases (created_at DESC, id DESC);
CREATE INDEX releases_group_idx ON releases (release_group_id);
CREATE INDEX releases_edition_idx ON releases (edition_id) WHERE edition_id IS NOT NULL;
CREATE INDEX new_music_source_idx ON new_music (source, release_id);
CREATE INDEX reviews_release_score_idx ON reviews (release_id, score);
DROP INDEX reviews_release_idx;

DROP INDEX artists_details_due_idx;
CREATE INDEX artists_details_due_idx ON artists (details_due_at) WHERE details_due_at IS NOT NULL AND credited;

-- +goose Down
DROP INDEX artists_details_due_idx;
CREATE INDEX artists_details_due_idx ON artists (details_due_at) WHERE details_due_at IS NOT NULL;

CREATE INDEX reviews_release_idx ON reviews (release_id);
DROP INDEX reviews_release_score_idx, new_music_source_idx, releases_edition_idx, releases_group_idx, releases_created_idx, releases_newest_idx;
ALTER TABLE artists DROP COLUMN credited, DROP COLUMN sort_search, DROP COLUMN name_search;
ALTER TABLE release_artists DROP COLUMN name_search;
ALTER TABLE releases DROP COLUMN title_search;
DROP FUNCTION stored_search_text;
DROP EXTENSION pg_trgm;
