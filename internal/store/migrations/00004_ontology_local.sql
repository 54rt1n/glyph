-- +goose Up
-- A regenerable cache, independent of the user-managed imported snapshot.
CREATE TABLE ontology_local_cache (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    revision INTEGER NOT NULL CHECK (revision > 0),
    source_generation INTEGER NOT NULL,
    compiler_version INTEGER NOT NULL,
    payload BLOB NOT NULL
);

-- +goose Down
DROP TABLE ontology_local_cache;
