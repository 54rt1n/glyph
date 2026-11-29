package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/54rt1n/glyph/internal/ontology"
)

var ErrOntologyCompile = errors.New("local ontology cache could not be ensured")

type localCache struct {
	revision   int64
	generation int64
	compiler   int
	payload    []byte
}

func readLocalCache(ctx context.Context, db queryer) (c localCache, gen int64, err error) {
	err = db.QueryRowContext(ctx, `
		SELECT clock.generation, COALESCE(cache.revision,0), COALESCE(cache.source_generation,-1),
		       COALESCE(cache.compiler_version,0), COALESCE(cache.payload,X'')
		  FROM ontology_source_clock clock
		  LEFT JOIN ontology_local_cache cache ON cache.singleton = clock.singleton
		 WHERE clock.singleton = 1`).Scan(&gen, &c.revision, &c.generation, &c.compiler, &c.payload)
	return c, gen, err
}

func (c localCache) current(gen int64) bool {
	return c.revision > 0 && c.generation == gen && c.compiler == ontology.LocalCompilerVersion
}

type localCompiler func(context.Context, string, []ontology.LocalSource) (ontology.LocalIndex, error)

// EnsureOntologyReport is called only by report commands. Warm readers use a
// deferred WAL snapshot, not the writer lock. The second cache check under
// SQLite's immediate transaction coalesces concurrent misses. Compilation
// and publication observe the same authored state and imported revision.
func (s *Store) EnsureOntologyReport(ctx context.Context, term string, offset, limit int) (ontology.Report, error) {
	return s.ensureOntologyReport(ctx, term, offset, limit, ontology.CompileLocal)
}

func (s *Store) ensureOntologyReport(ctx context.Context, term string, offset, limit int, compile localCompiler) (report ontology.Report, err error) {
	err = s.ontologyRead(ctx, func(db queryer) error {
		c, gen, err := readLocalCache(ctx, db)
		if err != nil || !c.current(gen) {
			return err
		}
		report, err = renderLocalCache(ctx, db, c, term, offset, limit)
		return err
	})
	if err == nil && report.Revision == 0 {
		report, err = s.refreshOntologyReport(ctx, term, offset, limit, compile)
	}
	if err != nil {
		return ontology.Report{}, fmt.Errorf("%w: %s; check store access and retry glyph ontology", ErrOntologyCompile, err)
	}
	return report, nil
}

func (s *Store) refreshOntologyReport(ctx context.Context, term string, offset, limit int, compile localCompiler) (ontology.Report, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ontology.Report{}, err
	}
	defer tx.Rollback()
	c, gen, err := readLocalCache(ctx, tx)
	if err != nil {
		return ontology.Report{}, err
	}
	if c.current(gen) {
		return renderLocalCache(ctx, tx, c, term, offset, limit)
	}
	// -1 means the compiler receives all input rows, not an export page.
	inv, _, err := ontologyInventory(ctx, tx, "", -1, true)
	if err != nil {
		return ontology.Report{}, err
	}
	// Mutation followed by exact reversion: certify the observed new clock
	// value, but do not recompile the identical corpus or advance revision.
	var previous ontology.LocalIndex
	if c.compiler == ontology.LocalCompilerVersion && c.revision > 0 && json.Unmarshal(c.payload, &previous) == nil && previous.Corpus == inv.Corpus {
		if _, err := tx.ExecContext(ctx, "UPDATE ontology_local_cache SET source_generation = ? WHERE singleton = 1", gen); err != nil {
			return ontology.Report{}, err
		}
	} else {
		index, err := compile(ctx, inv.Corpus, inv.Sources)
		if err != nil {
			return ontology.Report{}, err
		}
		c.payload, err = json.Marshal(index)
		if err != nil {
			return ontology.Report{}, err
		}
		c.revision++
		c.compiler = ontology.LocalCompilerVersion
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO ontology_local_cache (singleton,revision,source_generation,compiler_version,payload)
			VALUES (1,?,?,?,?)
			ON CONFLICT(singleton) DO UPDATE SET revision=excluded.revision,
				source_generation=excluded.source_generation,compiler_version=excluded.compiler_version,payload=excluded.payload`,
			c.revision, gen, c.compiler, c.payload); err != nil {
			return ontology.Report{}, err
		}
	}
	report, err := renderLocalCache(ctx, tx, c, term, offset, limit)
	if err != nil {
		return ontology.Report{}, err
	}
	if err := tx.Commit(); err != nil {
		return ontology.Report{}, err
	}
	return report, nil
}

func renderLocalCache(ctx context.Context, db queryer, c localCache, term string, offset, limit int) (ontology.Report, error) {
	var local ontology.LocalIndex
	if err := json.Unmarshal(c.payload, &local); err != nil {
		return ontology.Report{}, fmt.Errorf("read local cache: %w", err)
	}
	imported, err := readPublication(ctx, db)
	if err != nil {
		return ontology.Report{}, err
	}
	report := ontology.BuildLocalReport(local, c.revision, c.compiler, imported.proposal, imported.revision, term, offset, limit)
	return report, fillOntologySummaries(ctx, db, &report)
}
