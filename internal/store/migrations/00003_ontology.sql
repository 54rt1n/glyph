-- +goose Up
-- The generated index is one versioned, atomically replaceable snapshot.
-- Source IDs are historical citations, not foreign keys: a forgotten glyph
-- must not silently alter a published snapshot or erase review decisions.
CREATE TABLE ontology_snapshot (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    revision INTEGER NOT NULL CHECK (revision > 0),
    source_generation INTEGER NOT NULL,
    payload BLOB NOT NULL
);

-- A local change counter only skips hashing when source inputs cannot have
-- changed. On a mismatch, compare real fingerprints (including reversions).
CREATE TABLE ontology_source_clock (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    generation INTEGER NOT NULL
);
INSERT INTO ontology_source_clock VALUES (1, 0);

-- +goose StatementBegin
CREATE TRIGGER ontology_glyph_insert
AFTER INSERT ON glyphs
BEGIN
    UPDATE ontology_source_clock SET generation = generation + 1 WHERE singleton = 1;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER ontology_glyph_update
AFTER UPDATE OF id, summary, body, type, meta ON glyphs
WHEN old.id IS NOT new.id OR old.summary IS NOT new.summary OR old.body IS NOT new.body OR old.type IS NOT new.type OR old.meta IS NOT new.meta
BEGIN
    UPDATE ontology_source_clock SET generation = generation + 1 WHERE singleton = 1;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER ontology_glyph_delete
AFTER DELETE ON glyphs
BEGIN
    UPDATE ontology_source_clock SET generation = generation + 1 WHERE singleton = 1;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER ontology_tag_insert
AFTER INSERT ON glyph_tags
BEGIN
    UPDATE ontology_source_clock SET generation = generation + 1 WHERE singleton = 1;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER ontology_tag_update
AFTER UPDATE ON glyph_tags
BEGIN
    UPDATE ontology_source_clock SET generation = generation + 1 WHERE singleton = 1;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER ontology_tag_delete
AFTER DELETE ON glyph_tags
BEGIN
    UPDATE ontology_source_clock SET generation = generation + 1 WHERE singleton = 1;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER ontology_ref_insert
AFTER INSERT ON glyph_refs
BEGIN
    UPDATE ontology_source_clock SET generation = generation + 1 WHERE singleton = 1;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER ontology_ref_update
AFTER UPDATE ON glyph_refs
BEGIN
    UPDATE ontology_source_clock SET generation = generation + 1 WHERE singleton = 1;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER ontology_ref_delete
AFTER DELETE ON glyph_refs
BEGIN
    UPDATE ontology_source_clock SET generation = generation + 1 WHERE singleton = 1;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER ontology_link_insert
AFTER INSERT ON edges
BEGIN
    UPDATE ontology_source_clock SET generation = generation + 1 WHERE singleton = 1;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER ontology_link_update
AFTER UPDATE OF id,src,dst,rel ON edges
BEGIN
    UPDATE ontology_source_clock SET generation = generation + 1 WHERE singleton = 1;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER ontology_link_delete
AFTER DELETE ON edges
BEGIN
    UPDATE ontology_source_clock SET generation = generation + 1 WHERE singleton = 1;
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER ontology_link_insert;
DROP TRIGGER ontology_link_update;
DROP TRIGGER ontology_link_delete;
DROP TRIGGER ontology_glyph_insert;
DROP TRIGGER ontology_glyph_update;
DROP TRIGGER ontology_glyph_delete;
DROP TRIGGER ontology_tag_insert;
DROP TRIGGER ontology_tag_update;
DROP TRIGGER ontology_tag_delete;
DROP TRIGGER ontology_ref_insert;
DROP TRIGGER ontology_ref_update;
DROP TRIGGER ontology_ref_delete;
DROP TABLE ontology_source_clock;
DROP TABLE ontology_snapshot;
