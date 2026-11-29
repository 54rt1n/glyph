package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/54rt1n/glyph/internal/articles"
	"github.com/54rt1n/glyph/internal/config"
	"github.com/54rt1n/glyph/internal/embed"
)

type articleRegistry struct {
	rev   int64
	paths []string
}

func readArticleRegistry(ctx context.Context, db queryer) (r articleRegistry, err error) {
	if err = db.QueryRowContext(ctx, "SELECT revision FROM ontology_article_registry_clock").Scan(&r.rev); err != nil {
		return r, err
	}
	rows, err := db.QueryContext(ctx, "SELECT path FROM ontology_article_registry ORDER BY path")
	if err != nil {
		return r, err
	}
	defer rows.Close()
	r.paths = []string{}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return r, err
		}
		r.paths = append(r.paths, p)
	}
	return r, rows.Err()
}

func (s *Store) ArticlePaths(ctx context.Context) (paths []string, err error) {
	err = s.ontologyRead(ctx, func(db queryer) error {
		reg, e := readArticleRegistry(ctx, db)
		paths = reg.paths
		return e
	})
	return paths, err
}

// ChangeArticleSources changes scope only: no source data is read or removed.
func (s *Store) ChangeArticleSources(ctx context.Context, paths []string, add bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt := "DELETE FROM ontology_article_registry WHERE path=?"
	if add {
		stmt = "INSERT OR IGNORE INTO ontology_article_registry(path) VALUES(?)"
	}
	changed := int64(0)
	for _, p := range paths {
		res, err := tx.ExecContext(ctx, stmt, p)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		changed += n
	}
	if add {
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM ontology_article_registry").Scan(&n); err != nil {
			return err
		}
		if n > articles.MaxSources {
			return fmt.Errorf("at most %d articles may be registered", articles.MaxSources)
		}
	}
	if changed > 0 {
		if _, err := tx.ExecContext(ctx, "UPDATE ontology_article_registry_clock SET revision=revision+1 WHERE singleton=1"); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type articlePublication struct {
	reg      articleRegistry
	revision int64
	manifest string
	data     []byte
}

func readArticlePublication(ctx context.Context, db queryer, r articleRegistry) (p articlePublication, err error) {
	p.reg = r
	err = db.QueryRowContext(ctx, "SELECT revision,manifest,payload FROM ontology_article_index WHERE singleton=1").
		Scan(&p.revision, &p.manifest, &p.data)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return p, err
}

type articleExtract func(articles.Input) articles.Extraction
type articleProfile func() articles.ModelProfile

func articleModel(proj config.Project) articles.ModelProfile {
	const maxSettings = 64 << 10
	info, err := os.Stat(proj.ConfigPath())
	if errors.Is(err, os.ErrNotExist) {
		return articles.ModelProfile{Key: "none"}
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxSettings {
		return articles.ModelProfile{Key: "invalid-settings"}
	}
	f, err := os.Open(proj.ConfigPath())
	if err != nil {
		return articles.ModelProfile{Key: "invalid-settings"}
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxSettings+1))
	var settings config.Settings
	if err != nil || len(raw) > maxSettings || json.Unmarshal(raw, &settings) != nil {
		return articles.ModelProfile{Key: "invalid-settings"}
	}
	key, model, ready := embed.LocalProfile(settings)
	p := articles.ModelProfile{Key: key, Model: model}
	if ready {
		p.Load = func() (embed.Embedder, error) { return embed.Load(settings) }
	}
	return p
}

// EnsureArticles is called only by report commands. Hashing, phrase extraction
// and optional embedding all happen outside SQLite's writer transaction.
func (s *Store) EnsureArticles(ctx context.Context, proj config.Project) (*articles.Index, int64, error) {
	return s.ensureArticles(ctx, proj.Root, articles.Extract, func() articles.ModelProfile { return articleModel(proj) })
}

func (s *Store) ensureArticles(ctx context.Context, rootPath string, extract articleExtract, model articleProfile) (*articles.Index, int64, error) {
	var root *os.Root
	defer func() {
		if root != nil {
			root.Close()
		}
	}()
	for range 3 {
		var p articlePublication
		err := s.ontologyRead(ctx, func(db queryer) error {
			reg, err := readArticleRegistry(ctx, db)
			if err != nil {
				return err
			}
			if len(reg.paths) == 0 {
				return nil
			}
			p, err = readArticlePublication(ctx, db, reg)
			return err
		})
		if err != nil {
			return nil, 0, err
		}
		if len(p.reg.paths) == 0 {
			return nil, 0, nil
		}
		if root == nil {
			root, err = os.OpenRoot(rootPath)
			if err != nil {
				return nil, 0, err
			}
		}
		profile := model()
		inputs, err := articles.Observe(ctx, root, p.reg.paths)
		if errors.Is(err, articles.ErrChanged) {
			continue
		}
		if err != nil {
			return nil, 0, err
		}
		manifest := articles.Manifest(inputs, fmt.Sprintf("%d:%s", p.reg.rev, profile.Key))
		var previous articles.Index
		if p.revision > 0 {
			if err := json.Unmarshal(p.data, &previous); err != nil {
				return nil, 0, fmt.Errorf("decode cached article index: %w", err)
			}
		}
		if manifest == p.manifest {
			// Scope or model can change while files are being read.
			var current int64
			if err := s.db.QueryRowContext(ctx, "SELECT revision FROM ontology_article_registry_clock").Scan(&current); err != nil {
				return nil, 0, err
			}
			if current != p.reg.rev || model().Key != profile.Key || !articles.StillObserved(root, inputs) {
				continue
			}
			return &previous, p.revision, nil
		}
		extractions := map[string]articles.Extraction{}
		dirty := map[string]articles.Extraction{}
		err = s.ontologyRead(ctx, func(db queryer) error {
			for _, in := range inputs {
				if in.Status != "ready" {
					continue
				}
				var blob []byte
				err := db.QueryRowContext(ctx, `
					SELECT payload FROM ontology_article_extraction
					WHERE path=? AND fingerprint=? AND compiler_version=?`, in.Path, in.Fingerprint, articles.ExtractionVersion).Scan(&blob)
				if errors.Is(err, sql.ErrNoRows) {
					continue
				}
				if err != nil {
					return err
				}
				var x articles.Extraction
				if err := json.Unmarshal(blob, &x); err != nil {
					return err
				}
				extractions[in.Path] = x
			}
			return nil
		})
		if err != nil {
			return nil, 0, err
		}
		for _, in := range inputs {
			if err := ctx.Err(); err != nil {
				return nil, 0, err
			}
			if in.Status != "ready" {
				continue
			}
			if _, ok := extractions[in.Path]; !ok {
				x := extract(in)
				extractions[in.Path], dirty[in.Path] = x, x
			}
		}
		index, err := articles.Reconcile(ctx, inputs, extractions, profile, previous)
		if err != nil {
			return nil, 0, err
		}
		// Rehash immediately before attempting the short publication CAS.
		check, err := articles.Observe(ctx, root, p.reg.paths)
		if errors.Is(err, articles.ErrChanged) {
			continue
		}
		if err != nil {
			return nil, 0, err
		}
		if articles.Manifest(check, fmt.Sprintf("%d:%s", p.reg.rev, model().Key)) != manifest {
			continue
		}
		won, rev, err := s.publishArticles(ctx, root, check, p, manifest, profile.Key, model, dirty, index)
		if err != nil {
			return nil, 0, err
		}
		if won {
			return &index, rev, nil
		}
	}
	return nil, 0, fmt.Errorf("registered articles, model or cache changed repeatedly; retry glyph ontology")
}

func (s *Store) publishArticles(ctx context.Context, root *os.Root, observed []articles.Input, base articlePublication, manifest, modelKey string,
	model articleProfile, dirty map[string]articles.Extraction, index articles.Index) (bool, int64, error) {
	// Encode outside the lock as vector snapshots can be large.
	write := map[string][]byte{}
	for path, x := range dirty {
		raw, err := json.Marshal(x)
		if err != nil {
			return false, 0, err
		}
		write[path] = raw
	}
	raw, err := json.Marshal(index)
	if err != nil {
		return false, 0, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, 0, err
	}
	defer tx.Rollback()
	var reg, rev int64
	if err := tx.QueryRowContext(ctx, `SELECT revision,
		COALESCE((SELECT revision FROM ontology_article_index WHERE singleton=1),0)
		FROM ontology_article_registry_clock`).Scan(&reg, &rev); err != nil {
		return false, 0, err
	}
	if reg != base.reg.rev || rev != base.revision || model().Key != modelKey || !articles.StillObserved(root, observed) {
		return false, 0, nil
	}
	for _, in := range observed {
		blob, ok := write[in.Path]
		if !ok {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO ontology_article_extraction(path,fingerprint,compiler_version,payload)
			VALUES(?,?,?,?) ON CONFLICT(path) DO UPDATE SET fingerprint=excluded.fingerprint,
			compiler_version=excluded.compiler_version,payload=excluded.payload`, in.Path, in.Fingerprint, articles.ExtractionVersion, blob); err != nil {
			return false, 0, err
		}
	}
	rev++
	if _, err := tx.ExecContext(ctx, `INSERT INTO ontology_article_index(singleton,revision,manifest,payload) VALUES(1,?,?,?)
		ON CONFLICT(singleton) DO UPDATE SET revision=excluded.revision,manifest=excluded.manifest,payload=excluded.payload`,
		rev, manifest, raw); err != nil {
		return false, 0, err
	}
	return true, rev, tx.Commit()
}
