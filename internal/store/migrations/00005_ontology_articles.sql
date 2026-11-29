-- +goose Up
CREATE TABLE ontology_article_registry_clock (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    revision INTEGER NOT NULL
);
INSERT INTO ontology_article_registry_clock VALUES (1, 0);
CREATE TABLE ontology_article_registry (
    path TEXT PRIMARY KEY
) WITHOUT ROWID;

CREATE TABLE ontology_article_extraction (
    path TEXT PRIMARY KEY REFERENCES ontology_article_registry(path) ON DELETE CASCADE,
    fingerprint TEXT NOT NULL,
    compiler_version INTEGER NOT NULL,
    payload BLOB NOT NULL
) WITHOUT ROWID;

CREATE TABLE ontology_article_index (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    revision INTEGER NOT NULL CHECK (revision > 0),
    manifest TEXT NOT NULL,
    payload BLOB NOT NULL
);

-- +goose Down
DROP TABLE ontology_article_index;
DROP TABLE ontology_article_extraction;
DROP TABLE ontology_article_registry;
DROP TABLE ontology_article_registry_clock;
