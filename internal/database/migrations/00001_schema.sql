-- +goose Up
CREATE EXTENSION IF NOT EXISTS unaccent;

-- +goose StatementBegin
CREATE FUNCTION search_text(value text) RETURNS text
LANGUAGE sql STABLE PARALLEL SAFE
AS $$ SELECT lower(unaccent(value)) $$;
-- +goose StatementEnd

CREATE DOMAIN partial_date AS text COLLATE "C"
    CHECK (VALUE ~ '^\d{4}(-(0[1-9]|1[0-2])(-(0[1-9]|[12]\d|3[01]))?)?$');

CREATE TABLE artists (
    id uuid PRIMARY KEY,
    musicbrainz_id uuid NOT NULL UNIQUE,
    name text NOT NULL,
    sort_name text NOT NULL DEFAULT '',
    disambiguation text NOT NULL DEFAULT '',
    country text NOT NULL DEFAULT '',
    begin_date partial_date,
    end_date partial_date,
    ended boolean NOT NULL DEFAULT false,
    bio_text text NOT NULL DEFAULT '',
    bio_source_url text NOT NULL DEFAULT '',
    bio_license text NOT NULL DEFAULT '',
    image_key text NOT NULL DEFAULT '',
    details_due_at timestamptz DEFAULT now(),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX artists_details_due_idx ON artists (details_due_at) WHERE details_due_at IS NOT NULL;

CREATE TABLE artist_links (
    artist_id uuid NOT NULL REFERENCES artists ON DELETE CASCADE,
    position integer NOT NULL,
    type text NOT NULL,
    url text NOT NULL,
    PRIMARY KEY (artist_id, position)
);

CREATE TABLE releases (
    id uuid PRIMARY KEY,
    release_group_id uuid NOT NULL,
    edition_id uuid,
    recording_id uuid,
    title text NOT NULL,
    type text NOT NULL CHECK (type IN ('album', 'ep', 'single', 'broadcast', 'other', 'track')),
    secondary_types text[] NOT NULL DEFAULT '{}',
    release_date partial_date,
    first_release_date partial_date,
    disambiguation text NOT NULL DEFAULT '',
    edition_note text NOT NULL DEFAULT '',
    duration_ms bigint CHECK (duration_ms > 0),
    description_text text NOT NULL DEFAULT '',
    description_source_url text NOT NULL DEFAULT '',
    description_license text NOT NULL DEFAULT '',
    listen_count bigint NOT NULL DEFAULT 0,
    listener_count bigint NOT NULL DEFAULT 0,
    musicbrainz_rating double precision,
    musicbrainz_votes integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK ((type = 'track') = (recording_id IS NOT NULL))
);

CREATE UNIQUE INDEX releases_edition_key ON releases (release_group_id, edition_id) NULLS NOT DISTINCT WHERE recording_id IS NULL;
CREATE UNIQUE INDEX releases_recording_key ON releases (recording_id) WHERE recording_id IS NOT NULL;
CREATE INDEX releases_release_date_idx ON releases (release_date);

CREATE TABLE release_artists (
    release_id uuid NOT NULL REFERENCES releases ON DELETE CASCADE,
    position integer NOT NULL,
    artist_id uuid NOT NULL REFERENCES artists,
    name text NOT NULL,
    join_phrase text NOT NULL DEFAULT '',
    PRIMARY KEY (release_id, position)
);

CREATE INDEX release_artists_artist_idx ON release_artists (artist_id);

CREATE TABLE release_links (
    release_id uuid NOT NULL REFERENCES releases ON DELETE CASCADE,
    position integer NOT NULL,
    type text NOT NULL,
    url text NOT NULL,
    PRIMARY KEY (release_id, position)
);

CREATE TABLE media (
    release_id uuid NOT NULL REFERENCES releases ON DELETE CASCADE,
    position integer NOT NULL,
    format text NOT NULL DEFAULT '',
    title text NOT NULL DEFAULT '',
    PRIMARY KEY (release_id, position)
);

CREATE TABLE tracks (
    release_id uuid NOT NULL,
    medium_position integer NOT NULL,
    position integer NOT NULL,
    number text NOT NULL DEFAULT '',
    title text NOT NULL,
    duration_ms bigint CHECK (duration_ms > 0),
    recording_id uuid,
    PRIMARY KEY (release_id, medium_position, position),
    FOREIGN KEY (release_id, medium_position) REFERENCES media ON DELETE CASCADE
);

CREATE TABLE track_artists (
    release_id uuid NOT NULL,
    medium_position integer NOT NULL,
    track_position integer NOT NULL,
    position integer NOT NULL,
    artist_id uuid NOT NULL REFERENCES artists,
    name text NOT NULL,
    join_phrase text NOT NULL DEFAULT '',
    PRIMARY KEY (release_id, medium_position, track_position, position),
    FOREIGN KEY (release_id, medium_position, track_position) REFERENCES tracks ON DELETE CASCADE
);

CREATE INDEX track_artists_artist_idx ON track_artists (artist_id);

CREATE TABLE tags (
    id uuid PRIMARY KEY,
    name text NOT NULL CHECK (name <> ''),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX tags_name_key ON tags (lower(name));

CREATE TABLE release_tags (
    release_id uuid NOT NULL REFERENCES releases ON DELETE CASCADE,
    tag_id uuid NOT NULL REFERENCES tags ON DELETE CASCADE,
    source text NOT NULL CHECK (source IN ('musicbrainz', 'manual')),
    PRIMARY KEY (release_id, tag_id)
);

CREATE INDEX release_tags_tag_idx ON release_tags (tag_id);

CREATE TABLE covers (
    id uuid PRIMARY KEY,
    release_id uuid NOT NULL REFERENCES releases ON DELETE CASCADE,
    source text NOT NULL CHECK (source IN ('cover_art_archive', 'admin')),
    object_key text NOT NULL UNIQUE,
    shown boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX covers_release_idx ON covers (release_id);
CREATE UNIQUE INDEX covers_shown_key ON covers (release_id) WHERE shown;

CREATE TABLE users (
    id uuid PRIMARY KEY,
    username text NOT NULL,
    display_name text NOT NULL,
    bio text NOT NULL DEFAULT '',
    picture_key text NOT NULL DEFAULT '',
    password_hash text NOT NULL,
    admin boolean NOT NULL DEFAULT false,
    disabled boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX users_username_key ON users (lower(username));

CREATE TABLE refresh_tokens (
    token_hash bytea PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    session_id uuid NOT NULL,
    expires_at timestamptz NOT NULL,
    used_at timestamptz
);

CREATE INDEX refresh_tokens_user_idx ON refresh_tokens (user_id);
CREATE INDEX refresh_tokens_session_idx ON refresh_tokens (session_id);

CREATE TABLE reviews (
    id uuid PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users,
    release_id uuid NOT NULL REFERENCES releases,
    score integer NOT NULL CHECK (score BETWEEN 0 AND 100),
    text_markdown text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (user_id, release_id)
);

CREATE INDEX reviews_release_idx ON reviews (release_id);

CREATE TABLE lists (
    id uuid PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users,
    name text NOT NULL CHECK (name <> ''),
    description text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX lists_user_idx ON lists (user_id);

CREATE TABLE list_items (
    id uuid PRIMARY KEY,
    list_id uuid NOT NULL REFERENCES lists ON DELETE CASCADE,
    release_id uuid NOT NULL REFERENCES releases,
    position integer NOT NULL CHECK (position > 0),
    UNIQUE (list_id, release_id),
    UNIQUE (list_id, position) DEFERRABLE INITIALLY IMMEDIATE
);

CREATE INDEX list_items_release_idx ON list_items (release_id);

CREATE TABLE new_music (
    id uuid PRIMARY KEY,
    event_id text NOT NULL UNIQUE,
    release_id uuid NOT NULL REFERENCES releases ON DELETE CASCADE,
    source text NOT NULL,
    link text NOT NULL,
    publish_date timestamptz NOT NULL,
    special_label text NOT NULL DEFAULT ''
);

CREATE INDEX new_music_publish_date_idx ON new_music (publish_date DESC, id DESC);
CREATE INDEX new_music_release_idx ON new_music (release_id);

CREATE TABLE pending_items (
    id uuid PRIMARY KEY,
    kind text NOT NULL CHECK (kind IN ('unmatched_release', 'missing_cover', 'review_without_score')),
    status text NOT NULL CHECK (status IN ('retrying', 'escalated', 'resolved', 'dismissed')),
    topic text NOT NULL DEFAULT '',
    message_key text NOT NULL DEFAULT '',
    payload jsonb,
    malformed boolean NOT NULL DEFAULT false,
    release_id uuid REFERENCES releases ON DELETE CASCADE,
    retry_count integer NOT NULL DEFAULT 0,
    next_retry_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK ((status = 'retrying') = (next_retry_at IS NOT NULL))
);

CREATE UNIQUE INDEX pending_items_message_key ON pending_items (topic, message_key) WHERE topic <> '' AND NOT malformed;
CREATE INDEX pending_items_retry_idx ON pending_items (next_retry_at) WHERE status = 'retrying';
CREATE INDEX pending_items_release_idx ON pending_items (release_id);

CREATE TABLE pending_attempts (
    pending_item_id uuid NOT NULL REFERENCES pending_items ON DELETE CASCADE,
    attempted_at timestamptz NOT NULL DEFAULT now(),
    error text NOT NULL,
    PRIMARY KEY (pending_item_id, attempted_at)
);

CREATE TABLE legacy_albums (
    legacy_id bigint PRIMARY KEY,
    release_id uuid REFERENCES releases ON DELETE SET NULL,
    imported_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX legacy_albums_release_idx ON legacy_albums (release_id);

-- +goose Down
DROP TABLE legacy_albums, pending_attempts, pending_items, new_music, list_items, lists, reviews, refresh_tokens, users,
    covers, release_tags, tags, track_artists, tracks, media, release_links, release_artists, releases, artist_links, artists;
DROP DOMAIN partial_date;
DROP FUNCTION search_text;
