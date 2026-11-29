package store

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/54rt1n/glyph/internal/ontology"
	"github.com/54rt1n/glyph/internal/types"
)

var ontCtx = context.Background()

func etchSource(t *testing.T, s *Store, id, body string) {
	t.Helper()
	g := &types.Glyph{ID: id, Summary: id, Body: body, Type: "note", CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err := s.CreateGlyph(g); err != nil {
		t.Fatal(err)
	}
}

func inventoryFor(t *testing.T, s *Store, after string, limit int) OntologyInventory {
	t.Helper()
	inv, err := s.OntologyInventory(ontCtx, after, limit, true)
	if err != nil {
		t.Fatal(err)
	}
	return inv
}

func exportFor(t *testing.T, s *Store) ontology.Proposal {
	t.Helper()
	p, err := s.ExportOntology(ontCtx)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func reportFor(t *testing.T, s *Store, term string, offset, limit int) ontology.Report {
	t.Helper()
	r, err := s.OntologyReport(ontCtx, term, offset, limit)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func encodeProposal(t *testing.T, p ontology.Proposal) []byte {
	t.Helper()
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func attempt(t *testing.T, s *Store, p ontology.Proposal, review, validate bool, want string) OntologyResult {
	t.Helper()
	r, err := s.ApplyOntology(ontCtx, bytes.NewReader(encodeProposal(t, p)), review, validate)
	if want != "" {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("expected %q, got %v", want, err)
		}
		return r
	}
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func initialProposal(t *testing.T, s *Store) ontology.Proposal {
	t.Helper()
	etchSource(t, s, "g-b", "A map pin marks a location.")
	etchSource(t, s, "g-a", "A memory pin is a one-line view.")
	etchSource(t, s, "g-c", "A scratch note left outside this pass.")
	p := exportFor(t, s)
	for _, item := range inventoryFor(t, s, "", 2).Sources {
		p.Sources = append(p.Sources, item.SourceStamp)
	}
	p.Concepts = []ontology.Concept{
		{ID: "c-memory", Terms: ontology.Terms{Name: "Memory pin", Scope: "Retrieval", Definition: "A one-line glyph view.", Aliases: []string{"pin"}}, Evidence: ontology.Evidence{Provenance: "asserted", Sources: []string{"g-a"}}},
		{ID: "c-map", Terms: ontology.Terms{Name: "Map pin", Scope: "Maps", Definition: "A map location marker.", Aliases: []string{"Pin"}}, Evidence: ontology.Evidence{Provenance: "asserted", Sources: []string{"g-b"}}},
	}
	p.Relations = []ontology.Relation{{From: "c-memory", Kind: "contrasts-with", To: "c-map", Evidence: ontology.Evidence{Provenance: "inferred", Sources: []string{"g-b", "g-a"}}}}
	return p
}

func TestOntologyPublicationAndReports(t *testing.T) {
	s := testStore(t)
	p := initialProposal(t, s)
	a, b := inventoryFor(t, s, "", 1), inventoryFor(t, s, "g-a", 1)
	if a.NextAfter != "g-a" || b.NextAfter != "g-b" || a.Total != 3 || a.Corpus != b.Corpus || a.Sources[0].Body == nil || a.Sources[0].ID != "g-a" {
		t.Fatalf("inventory: %+v %+v", a, b)
	}
	r := reportFor(t, s, "", 0, 8)
	if r.Status != "not_generated" || r.Coverage.Unprocessed != 3 || r.Concepts.Total != 0 {
		t.Fatalf("before apply %+v", r)
	}
	if result := attempt(t, s, p, false, true, ""); result.Status != "valid" || result.Revision != 0 {
		t.Fatalf("validate: %+v", result)
	}
	if *exportFor(t, s).BaseRevision != 0 {
		t.Fatal("validate published a revision")
	}
	if result := attempt(t, s, p, false, false, ""); result.Status != "applied" || result.Revision != 1 {
		t.Fatalf("apply: %+v", result)
	}
	// Stored canonical order makes reorder/replay safe.
	p.Concepts[0], p.Concepts[1] = p.Concepts[1], p.Concepts[0]
	for _, next := range []ontology.Proposal{p, exportFor(t, s)} {
		if result := attempt(t, s, next, false, false, ""); result.Status != "unchanged" || result.Revision != 1 {
			t.Fatalf("replay: %+v", result)
		}
	}
	r = reportFor(t, s, "", 0, 1)
	want := ontology.Coverage{Current: 3, Indexed: 2, Unprocessed: 1}
	if r.Coverage != want || r.Concepts.Total != 2 || len(r.Concepts.Items) != 1 || r.Concepts.Items[0].ID != "c-map" ||
		r.Ambiguities.Total != 1 || r.Ambiguities.Items[0].Concepts.Total != 2 || r.Freshness != "current" {
		t.Fatalf("overview: %+v", r)
	}
	aJSON, _ := json.Marshal(r)
	bJSON, _ := json.Marshal(reportFor(t, s, "", 0, 1))
	if !bytes.Equal(aJSON, bJSON) {
		t.Fatal("non-deterministic report")
	}
	r = reportFor(t, s, " PIN ", 1, 1)
	if r.Status != "ambiguous" || r.Concepts.Items[0].ID != "c-memory" {
		t.Fatalf("ambiguous lookup: %+v", r)
	}
	r = reportFor(t, s, "Memory pin", 0, 1)
	d := r.Detail
	if d == nil || d.Sources.Items[0].Status != "current" || d.Relations.Items[0].Other.ID != "c-map" ||
		d.Relations.Items[0].Sources.Total != 2 || len(d.Relations.Items[0].Sources.Items) != 1 {
		t.Fatalf("drilldown: %+v", d)
	}
	if result := reportFor(t, s, "g-a", 0, 1); result.Status != "not_found" {
		t.Fatalf("unknown lookup: %+v", result)
	}
	gs, total, err := s.ListGlyphs(ListFilter{})
	if err != nil || total != 3 || len(gs) != 3 || gs[0].Starred {
		t.Fatalf("authored memory: %d / %v / %v", total, gs, err)
	}
}

func TestOntologyRejectsBadSourcesGraphAndRevision(t *testing.T) {
	s := testStore(t)
	p := initialProposal(t, s)
	good := encodeProposal(t, p)
	for _, test := range []struct {
		edit  func(*ontology.Proposal)
		error string
	}{
		{func(p *ontology.Proposal) { p.Concepts[0].Sources[0] = "g-unknown" }, "unknown or unlisted source"},
		{func(p *ontology.Proposal) {
			p.Sources[0].ID = "g-unknown"
			p.Concepts[0].Sources[0] = "g-unknown"
			p.Relations[0].Sources[1] = "g-unknown"
		}, "unknown or deleted source"},
		{func(p *ontology.Proposal) { p.Relations[0].To = "c-never" }, "unknown endpoint"},
		{func(p *ontology.Proposal) { p.Relations[0].Provenance = "reviewed" }, "requires a correction"},
		{func(p *ontology.Proposal) {
			q := p.Relations[0]
			q.Kind = "is-a"
			p.Relations[0].Kind = q.Kind
			q.From, q.To = q.To, q.From
			p.Relations = append(p.Relations, q)
		}, "cycle"},
		{func(p *ontology.Proposal) { p.Concepts[1].ID = p.Concepts[0].ID }, "duplicate concept id"},
		{func(p *ontology.Proposal) { p.Concepts[0].Aliases = append(p.Concepts[0].Aliases, " PIN") }, "invalid or duplicate alias"},
		{func(p *ontology.Proposal) {
			p.Corrections = []ontology.Correction{{ID: "c-nowhere", Terms: p.Concepts[0].Terms, Reason: "Spurious"}}
		}, "requires --review and an active concept"},
		{func(p *ontology.Proposal) { *p.BaseRevision = 7 }, "revision conflict"},
	} {
		var next ontology.Proposal
		if err := json.Unmarshal(good, &next); err != nil {
			t.Fatal(err)
		}
		test.edit(&next)
		attempt(t, s, next, true, false, test.error)
	}
	if r := reportFor(t, s, "", 0, 8); r.Revision != 0 {
		t.Fatalf("failed validation wrote index: %+v", r)
	}
}

func TestOntologyReviewSurvivesStalenessAndRefresh(t *testing.T) {
	s := testStore(t)
	p := initialProposal(t, s)
	p.Corrections = append(p.Corrections, ontology.Correction{
		ID: "c-memory", Terms: ontology.Terms{Name: "Glyph pin", Scope: "Glyph retrieval", Definition: "A compact one-line view of an authored glyph.", Aliases: []string{"pin"}}, Reason: "Use the CLI vocabulary.",
	})
	p.RejectedMerges = append(p.RejectedMerges, ontology.RejectedMerge{A: "c-memory", B: "c-map", Reason: "Different scopes and referents."})
	attempt(t, s, p, false, false, "requires --review")
	attempt(t, s, p, true, false, "")
	if d := reportFor(t, s, "c-memory", 0, 8).Detail; d.Provenance != "reviewed" || d.SourceProvenance != "asserted" || d.Name != "Glyph pin" {
		t.Fatalf("review overlay: %+v", d)
	}
	focus := true
	if _, _, err := s.AmendGlyph("g-a", GlyphPatch{Starred: &focus}); err != nil {
		t.Fatal(err)
	}
	if r := reportFor(t, s, "c-memory", 0, 8); r.Freshness != "current" {
		t.Fatalf("focus affected inventory: %+v", r)
	}
	body := "Memory pins show a single line, not a full note."
	if _, _, err := s.AmendGlyph("g-a", GlyphPatch{Body: &body}); err != nil {
		t.Fatal(err)
	}
	r := reportFor(t, s, "c-memory", 0, 8)
	if r.Freshness != "stale" || r.Coverage.Changed != 1 || r.Detail.Sources.Items[0].Status != "changed" {
		t.Fatalf("change not exposed: %+v", r)
	}
	attempt(t, s, p, false, false, "stale source")

	next := exportFor(t, s)
	next.Sources[0].Fingerprint = inventoryFor(t, s, "", 3).Sources[0].Fingerprint
	attempt(t, s, next, false, false, "stale corpus")
	next.Corpus = inventoryFor(t, s, "", 3).Corpus
	saved := next.RejectedMerges
	next.RejectedMerges = []ontology.RejectedMerge{}
	attempt(t, s, next, false, false, "was omitted")
	next.RejectedMerges = saved
	oldConcepts, oldRelations := next.Concepts, next.Relations
	next.Concepts = next.Concepts[1:]
	next.Relations = []ontology.Relation{}
	attempt(t, s, next, false, false, "cannot drop reviewed concept")
	next.Concepts, next.Relations = oldConcepts, oldRelations
	next.Concepts[1].Definition = "Agent tried different wording."
	attempt(t, s, next, false, false, "")
	r = reportFor(t, s, "c-memory", 0, 8)
	if r.Revision != 2 || r.Freshness != "current" || r.Detail.Definition != p.Corrections[0].Definition || r.Detail.RejectedMerges.Total != 1 {
		t.Fatalf("refresh lost review: %+v", r)
	}

	if err := s.DeleteGlyph("g-b"); err != nil {
		t.Fatal(err)
	}
	r = reportFor(t, s, "c-map", 0, 8)
	if r.Coverage.Deleted != 1 || r.Detail.Sources.Items[0].Status != "deleted" {
		t.Fatalf("deletion not exposed: %+v", r)
	}
	next = exportFor(t, s)
	attempt(t, s, next, false, false, "unknown or deleted source")
	next.Corpus = inventoryFor(t, s, "", 3).Corpus
	next.Sources = next.Sources[:1]
	next.Concepts = next.Concepts[1:]
	next.Relations = []ontology.Relation{}
	attempt(t, s, next, false, false, "")
	actual := exportFor(t, s)
	if !reflect.DeepEqual(actual.RejectedMerges, saved) || reportFor(t, s, "c-map", 0, 8).Status != "not_found" {
		t.Fatalf("retirement lost decision: %+v", actual)
	}
}

func TestOntologyConcurrentReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "glyph.db")
	a, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	first := initialProposal(t, a)
	rawA := encodeProposal(t, first)
	first.Concepts[0].Definition = "Other candidate wording."
	rawB := encodeProposal(t, first)
	start := make(chan struct{})
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for st, raw := range map[*Store][]byte{a: rawA, b: rawB} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := st.ApplyOntology(ontCtx, bytes.NewReader(raw), false, false)
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	success, conflicts := 0, 0
	for e := range errs {
		switch {
		case e == nil:
			success++
		case strings.Contains(e.Error(), "revision conflict"):
			conflicts++
		default:
			t.Fatal(e)
		}
	}
	if success != 1 || conflicts != 1 || *exportFor(t, a).BaseRevision != 1 {
		t.Fatalf("success=%d conflicts=%d", success, conflicts)
	}
}

func TestOntologyFingerprintInputs(t *testing.T) {
	a, b := testStore(t), testStore(t)
	tags := []string{"beta", "alpha"}
	refs := []types.Ref{{Kind: "path", Target: "b", Label: "B"}, {Kind: "path", Target: "a", Label: "A"}}
	mkGlyph(t, a, "g-a", "Same body", "note", tags, refs)
	mkGlyph(t, b, "g-a", "Same body", "note", []string{"alpha", "beta"}, []types.Ref{refs[1], refs[0]})
	p := exportFor(t, a)
	list := inventoryFor(t, a, "", 1)
	if other := inventoryFor(t, b, "", 1); list.Corpus != other.Corpus || !reflect.DeepEqual(list.Sources, other.Sources) {
		t.Fatalf("unexpected order drift: %+v vs %+v", list, other)
	}
	p.Sources = append(p.Sources, list.Sources[0].SourceStamp)
	attempt(t, a, p, false, false, "")
	if _, _, err := a.AmendGlyph("g-a", GlyphPatch{AddTags: []string{"gamma"}}); err != nil {
		t.Fatal(err)
	}
	if r := reportFor(t, a, "", 0, 8); r.Freshness != "stale" || r.Coverage.Changed != 1 {
		t.Fatalf("tag change not detected: %+v", r)
	}
	if _, _, err := a.AmendGlyph("g-a", GlyphPatch{RmTags: []string{"gamma"}}); err != nil {
		t.Fatal(err)
	}
	if r := reportFor(t, a, "", 0, 8); r.Freshness != "current" || r.Coverage.Changed != 0 {
		t.Fatalf("reverted source is not stale: %+v", r)
	}
	if _, _, err := a.AmendGlyph("g-a", GlyphPatch{RmRefs: []types.Ref{refs[0]}}); err != nil {
		t.Fatal(err)
	}
	if r := reportFor(t, a, "", 0, 8); r.Freshness != "stale" || r.Coverage.Changed != 1 {
		t.Fatalf("ref change not detected: %+v", r)
	}
}

func TestMigrateV2ToOntologyPreservesMemory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "glyph.db")
	db := openRawDB(t, path)
	applyThrough(t, db, 2)
	if _, err := db.Exec(`
		INSERT INTO glyphs (id,summary,body,created_at,updated_at,starred)
			VALUES ('g-a','Legacy summary','Original searchable text',1,1,1),('g-b','Other','Other text',1,1,0);
		INSERT INTO edges (id,src,dst,rel,created_at) VALUES ('e-a','g-a','g-b','supports',1);
		INSERT INTO glyph_tags (glyph_id,tag) VALUES ('g-a','legacy');
		INSERT INTO glyph_refs (id,glyph_id,kind,target,label,created_at)
			VALUES ('r-a','g-a','path','old.md','Old',1);
	`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	g, err := s.GetGlyph("g-a")
	if err != nil || !g.Starred || g.Summary != "Legacy summary" || len(g.Tags) != 1 || len(g.Refs) != 1 {
		t.Fatalf("migrated glyph: %+v %v", g, err)
	}
	linked, err := s.Related("g-a", 5)
	if err != nil || len(linked) != 1 || linked[0].ID != "g-b" {
		t.Fatalf("migration lost links: %+v %v", linked, err)
	}
	hits, err := s.Search("searchable", 5, nil, ListFilter{})
	if err != nil || len(hits) != 1 || hits[0].ID != "g-a" {
		t.Fatalf("migration damaged FTS: %+v %v", hits, err)
	}
	if r := reportFor(t, s, "", 0, 8); r.Status != "not_generated" || r.Coverage.Current != 2 {
		t.Fatalf("unexpected derived content: %+v", r)
	}
}

func TestOntologyAuthoredLinksAreInputs(t *testing.T) {
	s := testStore(t)
	p := initialProposal(t, s)
	link, err := s.CreateEdge("g-b", "g-a", "distinguishes")
	if err != nil {
		t.Fatal(err)
	}
	page := inventoryFor(t, s, "", 3)
	if page.Corpus == p.Corpus {
		t.Fatal("authored link did not affect corpus")
	}
	for i, id := range []string{"g-a", "g-b"} {
		src := page.Sources[i]
		if id != src.ID || p.Sources[i].Fingerprint == src.Fingerprint ||
			!strings.Contains(string(src.Links), `"from":"g-b","to":"g-a","kind":"distinguishes"`) {
			t.Fatalf("incident links did not preserve input and fingerprint: %+v", src)
		}
		p.Sources[i] = src.SourceStamp
	}
	p.Corpus = page.Corpus
	p.Relations[0].AuthoredLinks = []string{"e-unknown"}
	attempt(t, s, p, false, false, "unknown authored link")
	p.Relations[0].AuthoredLinks = []string{link.ID}
	p.Concepts[0].AuthoredLinks = []string{link.ID}
	attempt(t, s, p, false, false, "requires both endpoint glyphs")
	p.Concepts[0].AuthoredLinks = nil
	attempt(t, s, p, false, false, "")
	r := reportFor(t, s, "c-map", 0, 1)
	if r.Detail.Relations.Items[0].AuthoredLinks.Items[0] != link.ID {
		t.Fatal("authored link citation not displayed")
	}
	if _, err := s.db.Exec("UPDATE edges SET rel='amended' WHERE id=?", link.ID); err != nil {
		t.Fatal(err)
	}
	if r := reportFor(t, s, "", 0, 1); r.Freshness != "stale" || r.Coverage.Changed != 2 {
		t.Fatalf("link label change not detected: %+v", r)
	}
	attempt(t, s, p, false, false, "stale source")
	if _, err := s.db.Exec("DELETE FROM edges WHERE id=?", link.ID); err != nil {
		t.Fatal(err)
	}
	if now := inventoryFor(t, s, "", 3); now.Corpus == p.Corpus {
		t.Fatal("deleted link did not affect corpus")
	}
}
