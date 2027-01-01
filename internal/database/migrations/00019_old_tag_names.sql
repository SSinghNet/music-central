-- +goose Up
CREATE TABLE old_tag_names (
    name text PRIMARY KEY CHECK (name <> '' AND name = lower(name)),
    tag_id uuid REFERENCES tags ON DELETE SET NULL
);

CREATE INDEX old_tag_names_tag_idx ON old_tag_names (tag_id);

-- +goose Down
DROP TABLE old_tag_names;
