package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"

	"github.com/54rt1n/glyph/internal/ontology"
)

type OntologyInput = ontology.LocalSource

type OntologyInventory struct {
	Version   int             `json:"version"`
	Revision  int64           `json:"revision"`
	Corpus    string          `json:"corpus"`
	Total     int             `json:"total"`
	Sources   []OntologyInput `json:"sources"`
	NextAfter string          `json:"next_after,omitempty"`
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// ontologyRead uses one WAL snapshot without taking the writer lock used by
// Store.Begin. Use an explicit deferred transaction for the consistent read.
func (s *Store) ontologyRead(ctx context.Context, read func(queryer) error) error {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN DEFERRED"); err != nil {
		return err
	}
	defer conn.ExecContext(context.Background(), "ROLLBACK")
	return read(conn)
}

func (s *Store) OntologyInventory(ctx context.Context, after string, limit int, bodies bool) (inv OntologyInventory, err error) {
	err = s.ontologyRead(ctx, func(db queryer) error {
		var err error
		inv, _, err = ontologyInventory(ctx, db, after, limit, bodies)
		if err != nil {
			return err
		}
		return db.QueryRowContext(ctx, "SELECT COALESCE((SELECT revision FROM ontology_snapshot WHERE singleton = 1),0)").Scan(&inv.Revision)
	})
	return inv, err
}

func (s *Store) ExportOntology(ctx context.Context) (out ontology.Proposal, err error) {
	err = s.ontologyRead(ctx, func(db queryer) error {
		current, err := readPublication(ctx, db)
		if err != nil {
			return err
		}
		if current.revision == 0 {
			inv, _, err := ontologyInventory(ctx, db, "", 0, false)
			if err != nil {
				return err
			}
			out = ontology.Empty(inv.Corpus)
		} else {
			out = current.proposal
			out.BaseRevision = &current.revision
		}
		return nil
	})
	return out, err
}

type publication struct {
	revision   int64
	generation int64
	proposal   ontology.Proposal
	payload    []byte
}

func readPublication(ctx context.Context, db queryer) (p publication, err error) {
	err = db.QueryRowContext(ctx, "SELECT revision,source_generation,payload FROM ontology_snapshot WHERE singleton = 1").
		Scan(&p.revision, &p.generation, &p.payload)
	if errors.Is(err, sql.ErrNoRows) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal(p.payload, &p.proposal); err != nil {
		return p, fmt.Errorf("read ontology snapshot: %w", err)
	}
	return p, nil
}

func (s *Store) OntologyReport(ctx context.Context, term string, offset, limit int) (report ontology.Report, err error) {
	err = s.ontologyRead(ctx, func(db queryer) error {
		p, err := readPublication(ctx, db)
		if err != nil {
			return err
		}
		var gen int64
		var total int
		if err := db.QueryRowContext(ctx, `SELECT generation,(SELECT count(*) FROM glyphs)
			FROM ontology_source_clock WHERE singleton = 1`).Scan(&gen, &total); err != nil {
			return err
		}
		corpus := p.proposal.Corpus
		live := map[string]string{}
		switch {
		case p.revision == 0:
			// No index or citations yet; no source bytes needed.
		case gen == p.generation:
			for _, stamp := range p.proposal.Sources {
				live[stamp.ID] = stamp.Fingerprint
			}
		default:
			inv, stamps, err := ontologyInventory(ctx, db, "", 0, false)
			if err != nil {
				return err
			}
			corpus, live = inv.Corpus, stamps
		}
		report = ontology.BuildReport(p.proposal, p.revision, corpus, total, live, term, offset, limit)
		return fillOntologySummaries(ctx, db, &report)
	})
	return report, err
}

func fillOntologySummaries(ctx context.Context, db queryer, report *ontology.Report) error {
	if report.Detail != nil {
		for i := range report.Detail.Sources.Items {
			link := &report.Detail.Sources.Items[i]
			if link.Status == "deleted" {
				continue
			}
			var e AuthoredEntry
			var body string
			if err := db.QueryRowContext(ctx, "SELECT "+entryColumns+" FROM glyphs g WHERE id = ?", link.ID).
				Scan(&e.ID, &e.Summary, &body, &e.Type, &e.Starred); err != nil {
				return err
			}
			fillTopicSummary(&e, body)
			link.CurrentSummary = e.Summary
		}
	}
	return nil
}

// Include every field shown to the extractor, except the ID (bound at corpus
// level). Exclude focus, wall time and embeddings: not extraction inputs.
// Incident links fingerprint both endpoints; keep all aggregates ordered.
const inventoryQuery = `
	SELECT g.id, COALESCE(g.summary,''), g.body, COALESCE(g.type,''), COALESCE(g.meta,''),
		(SELECT json_group_array(tag ORDER BY tag) FROM glyph_tags WHERE glyph_id = g.id),
		(SELECT json_group_array(json_object('kind',kind,'target',target,'label',COALESCE(label,'')) ORDER BY kind,target,label)
		 FROM glyph_refs WHERE glyph_id = g.id),
		(SELECT json_group_array(json_object('id',id,'from',src,'to',dst,'kind',rel) ORDER BY src,dst,rel,id)
		 FROM edges WHERE src = g.id OR dst = g.id)
	FROM glyphs g ORDER BY g.id`

func ontologyInventory(ctx context.Context, db queryer, after string, limit int, bodies bool) (OntologyInventory, map[string]string, error) {
	inv := OntologyInventory{Version: ontology.Version, Sources: []OntologyInput{}}
	live := map[string]string{}
	rows, err := db.QueryContext(ctx, inventoryQuery)
	if err != nil {
		return inv, nil, err
	}
	defer rows.Close()
	corpus := sha256.New()
	writeField(corpus, "glyph-ontology-corpus/v1")
	for rows.Next() {
		var src OntologyInput
		var body, tags, refs, links string
		if err := rows.Scan(&src.ID, &src.Summary, &body, &src.Type, &src.Meta, &tags, &refs, &links); err != nil {
			return inv, nil, err
		}
		h := sha256.New()
		for _, field := range []string{"glyph-ontology-source/v1", src.Summary, body, src.Type, src.Meta, tags, refs, links} {
			writeField(h, field)
		}
		src.Fingerprint = hex.EncodeToString(h.Sum(nil))
		live[src.ID] = src.Fingerprint
		writeField(corpus, src.ID)
		writeField(corpus, src.Fingerprint)
		if limit != 0 && src.ID > after {
			switch {
			case limit < 0 || len(inv.Sources) < limit:
				src.Tags, src.Refs, src.Links = json.RawMessage(tags), json.RawMessage(refs), json.RawMessage(links)
				if bodies {
					src.Body = &body
				}
				inv.Sources = append(inv.Sources, src)
			case inv.NextAfter == "":
				inv.NextAfter = inv.Sources[limit-1].ID
			}
		}
	}
	inv.Total = len(live)
	inv.Corpus = hex.EncodeToString(corpus.Sum(nil))
	return inv, live, rows.Err()
}

func writeField(h hash.Hash, s string) {
	var size [8]byte
	binary.BigEndian.PutUint64(size[:], uint64(len(s)))
	h.Write(size[:])
	io.WriteString(h, s)
}

type OntologyResult struct {
	Version        int    `json:"version"`
	Revision       int64  `json:"revision"`
	Status         string `json:"status"`
	BaseRevision   int64  `json:"base_revision"`
	ConceptCount   int    `json:"concept_count"`
	RelationCount  int    `json:"relation_count"`
	ChangesApplied bool   `json:"changes_applied"`
}

var (
	ErrOntologyProposal = errors.New("invalid ontology proposal")
	ErrOntologyStale    = errors.New("stale ontology input")
	ErrOntologyRevision = errors.New("ontology revision conflict")
)

// ApplyOntology decodes outside the writer transaction. Inside, a single
// immediate transaction guards revision, current evidence and replacement
// against both other applies and ordinary glyph mutations.
func (s *Store) ApplyOntology(ctx context.Context, r io.Reader, review, validateOnly bool) (OntologyResult, error) {
	result := OntologyResult{Version: ontology.Version}
	next, err := ontology.Decode(r)
	if err != nil {
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			return result, err
		}
		return result, fmt.Errorf("%w: %s; correct proposal and run glyph ontology validate", ErrOntologyProposal, err)
	}
	result.BaseRevision, result.ConceptCount, result.RelationCount = *next.BaseRevision, len(next.Concepts), len(next.Relations)
	payload, err := json.Marshal(next)
	if err != nil {
		return result, err
	}
	// Keep exported content round-trippable even when escaping expands it.
	if len(payload)+1 > ontology.MaxPayload {
		return result, fmt.Errorf("%w: canonical proposal exceeds %d bytes; reduce the payload", ErrOntologyProposal, ontology.MaxPayload)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	st, err := readPublication(ctx, tx)
	if err != nil {
		return result, err
	}
	result.Revision = st.revision
	replay := st.revision > 0 && *next.BaseRevision == st.revision-1 && bytes.Equal(st.payload, payload)
	if *next.BaseRevision != st.revision && !replay {
		return result, fmt.Errorf("%w: base %d, current %d; re-inventory, export and reconcile again", ErrOntologyRevision, *next.BaseRevision, st.revision)
	}
	var generation int64
	if err := tx.QueryRowContext(ctx, "SELECT generation FROM ontology_source_clock WHERE singleton = 1").Scan(&generation); err != nil {
		return result, err
	}
	inv, live, err := ontologyInventory(ctx, tx, "", 0, false)
	if err != nil {
		return result, err
	}
	for _, stamp := range next.Sources {
		current, ok := live[stamp.ID]
		if !ok {
			return result, fmt.Errorf("%w: unknown or deleted source %q; re-inventory and reconcile again", ErrOntologyStale, stamp.ID)
		}
		if current != stamp.Fingerprint {
			return result, fmt.Errorf("%w: stale source %q: fingerprint changed; re-inventory and reconcile again", ErrOntologyStale, stamp.ID)
		}
	}
	if next.Corpus != inv.Corpus {
		return result, fmt.Errorf("%w: stale corpus: sources changed; re-inventory and reconcile again", ErrOntologyStale)
	}
	if err := checkAuthoredEvidence(ctx, tx, next); err != nil {
		return result, err
	}
	if replay {
		result.Status = "unchanged"
		if validateOnly {
			result.Status = "valid"
		}
		return result, nil
	}
	if err := ontology.CheckReviews(st.proposal, next, live, review); err != nil {
		return result, fmt.Errorf("%w: %s", ErrOntologyProposal, err)
	}
	if validateOnly {
		result.Status = "valid"
		return result, nil
	}
	// Skip an identical replacement from a freshly exported base, too.
	if st.revision > 0 {
		base := st.revision - 1
		next.BaseRevision = &base
		normalized, err := json.Marshal(next)
		if err != nil {
			return result, err
		}
		if bytes.Equal(st.payload, normalized) {
			result.Status = "unchanged"
			return result, nil
		}
	}
	rev := st.revision + 1
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO ontology_snapshot (singleton,revision,source_generation,payload) VALUES (1,?,?,?)
		ON CONFLICT(singleton) DO UPDATE SET
			revision=excluded.revision,source_generation=excluded.source_generation,payload=excluded.payload`, rev, generation, payload); err != nil {
		return result, err
	}
	if err := tx.Commit(); err != nil {
		return result, err
	}
	result.Revision, result.Status, result.ChangesApplied = rev, "applied", true
	return result, nil
}

func checkAuthoredEvidence(ctx context.Context, db queryer, p ontology.Proposal) error {
	claims := []ontology.Evidence{}
	for _, c := range p.Concepts {
		if len(c.AuthoredLinks) > 0 {
			claims = append(claims, c.Evidence)
		}
	}
	for _, r := range p.Relations {
		if len(r.AuthoredLinks) > 0 {
			claims = append(claims, r.Evidence)
		}
	}
	if len(claims) == 0 {
		return nil
	}
	rows, err := db.QueryContext(ctx, "SELECT id, src, dst FROM edges")
	if err != nil {
		return err
	}
	defer rows.Close()
	links := map[string][2]string{}
	for rows.Next() {
		var id, src, dst string
		if err := rows.Scan(&id, &src, &dst); err != nil {
			return err
		}
		links[id] = [2]string{src, dst}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, c := range claims {
		if err := c.CheckAuthoredLinks(links); err != nil {
			return fmt.Errorf("%w: %s; inspect glyph ontology inventory", ErrOntologyProposal, err)
		}
	}
	return nil
}
