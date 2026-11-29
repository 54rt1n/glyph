package store

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/54rt1n/glyph/internal/ontology"
	"github.com/54rt1n/glyph/internal/types"
)

func localSource(t *testing.T, s *Store, id, kind, title, body string, tags ...string) {
	t.Helper()
	now := time.Now()
	if err := s.CreateGlyph(&types.Glyph{
		ID: id, Body: body, Summary: title, Type: kind, Tags: tags, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestLazyLocalColdWarmAndInvalidation(t *testing.T) {
	s := testStore(t)
	localSource(t, s, "g-aa", "concept", "Milestone", "An authored description.", "planning")
	localSource(t, s, "g-bb", "note", "Unrelated title", "# Concept: Milestone\nA map marker.", "planning")
	localSource(t, s, "g-cc", "note", "Milestone", "Milestone was mentioned; this is not an explicit concept.", "planning")
	count := 0
	compile := func(ctx context.Context, corpus string, ins []ontology.LocalSource) (ontology.LocalIndex, error) {
		count++
		return ontology.CompileLocal(ctx, corpus, ins)
	}
	run := func(q string) ontology.Report {
		t.Helper()
		r, err := s.ensureOntologyReport(ontCtx, q, 0, 8, compile)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	// Non-report reads don't publish or compile, including advanced handoffs.
	if _, _, err := s.ListGlyphs(ListFilter{}); err != nil {
		t.Fatal(err)
	}
	if exportFor(t, s).BaseRevision == nil {
		t.Fatal("no import template")
	}
	inventoryFor(t, s, "", 2)
	var persisted int
	if err := s.db.QueryRow("SELECT count(*) FROM ontology_local_cache").Scan(&persisted); err != nil || persisted != 0 {
		t.Fatalf("eager cache %d: %v", persisted, err)
	}

	r := run("Milestone") // show builds first, then resolves ambiguity.
	if count != 1 || r.Revision != 1 || r.Status != "ambiguous" || r.Concepts.Total != 2 || r.Coverage.Indexed != 3 ||
		r.Concepts.Items[0].Origin != ontology.LocalAuthoredConcept {
		t.Fatalf("cold report %+v; calls=%d", r, count)
	}
	r = run("")
	if r.TagGroups == nil || r.TagGroups.Items[0].SourceCount != 3 || r.Concepts.Total != 2 || r.Relations.Total != 0 || count != 1 {
		t.Fatalf("warm: %+v; calls=%d", r, count)
	}
	r = run("c-local-g-aa")
	if d := r.Detail; d == nil || d.SourceExcerpt != "An authored description." || d.Definition != "" || len(d.Aliases) != 0 || d.Sources.Items[0].CurrentSummary != "Milestone" {
		t.Fatalf("detail did not preserve excerpt: %+v", d)
	}
	star := true
	if _, _, err := s.AmendGlyph("g-aa", GlyphPatch{Starred: &star}); err != nil {
		t.Fatal(err)
	}
	if r = run(""); count != 1 || r.Revision != 1 {
		t.Fatal("focus edit rebuilt")
	}
	change := "Changed authored text."
	if _, _, err := s.AmendGlyph("g-aa", GlyphPatch{Body: &change}); err != nil {
		t.Fatal(err)
	}
	if r = run("c-local-g-aa"); r.Revision != 2 || r.Detail.SourceExcerpt != change || count != 2 {
		t.Fatalf("body amend not compiled: %+v; calls=%d", r, count)
	}
	if _, _, err := s.AmendGlyph("g-cc", GlyphPatch{AddTags: []string{"other"}}); err != nil {
		t.Fatal(err)
	}
	if r = run(""); r.Revision != 3 || r.TagGroups.Total != 2 || count != 3 {
		t.Fatalf("tag edit not compiled: %+v; calls=%d", r, count)
	}

	link, err := s.CreateEdge("g-bb", "g-aa", "contextualizes")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateEdge("g-aa", "g-cc", "similar"); err != nil {
		t.Fatal(err)
	}
	r = run("c-local-g-aa")
	if r.Revision != 4 || count != 4 || r.Detail.Relations.Total != 1 {
		t.Fatalf("links not compiled: %+v; calls=%d", r, count)
	}
	rel := r.Detail.Relations.Items[0]
	if rel.From != "c-local-g-bb" || rel.To != "c-local-g-aa" || rel.Kind != "contextualizes" || rel.Origin != ontology.LocalAuthoredLink ||
		rel.AuthoredLinks.Items[0] != link.ID {
		t.Fatalf("lost authored relation evidence %+v", rel)
	}
	if _, err := s.db.Exec("UPDATE edges SET rel='complements' WHERE id=?", link.ID); err != nil {
		t.Fatal(err)
	}
	if r = run(""); r.Revision != 5 || r.Relations.Items[0].Kind != "complements" {
		t.Fatalf("changed link not compiled: %+v", r)
	}
	if err := s.DeleteGlyph("g-bb"); err != nil {
		t.Fatal(err)
	}
	if r = run(""); r.Revision != 6 || r.Concepts.Total != 1 || r.Relations.Total != 0 || r.Coverage.Current != 2 {
		t.Fatalf("deleted source remained: %+v", r)
	}

	if _, err := s.db.Exec("UPDATE ontology_local_cache SET compiler_version=0"); err != nil {
		t.Fatal(err)
	}
	if r = run(""); r.Revision != 7 || r.CompilerVersion != ontology.LocalCompilerVersion || count != 7 {
		t.Fatalf("compiler did not invalidate: %+v; calls=%d", r, count)
	}
	undo := "Temporary"
	if _, _, err := s.AmendGlyph("g-aa", GlyphPatch{Body: &undo}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.AmendGlyph("g-aa", GlyphPatch{Body: &change}); err != nil {
		t.Fatal(err)
	}
	if r = run(""); r.Revision != 7 || count != 7 {
		t.Fatalf("exact reversion compiled: %+v; calls=%d", r, count)
	}
}

func TestLazyLocalEmptyAndFailureDoesNotPublish(t *testing.T) {
	s := testStore(t)
	r, err := s.EnsureOntologyReport(ontCtx, "", 0, 8)
	if err != nil || r.Status != "empty" || r.Revision != 1 || r.Coverage.Current != 0 {
		t.Fatalf("empty report %+v %v", r, err)
	}
	localSource(t, s, "g-c", "concept", "New", "A new concept.")
	failing := func(context.Context, string, []ontology.LocalSource) (ontology.LocalIndex, error) {
		return ontology.LocalIndex{}, errors.New("injected failure")
	}
	r, err = s.ensureOntologyReport(ontCtx, "", 0, 8, failing)
	if !errors.Is(err, ErrOntologyCompile) || !strings.Contains(err.Error(), "injected failure") || r.Revision != 0 {
		t.Fatalf("failure mislabeled current: %+v, %v", r, err)
	}
	var rev int
	if err := s.db.QueryRow("SELECT revision FROM ontology_local_cache").Scan(&rev); err != nil || rev != 1 {
		t.Fatalf("cache lost: %d %v", rev, err)
	}
	if _, err := s.db.Exec("CREATE TRIGGER fail_local_update BEFORE UPDATE ON ontology_local_cache BEGIN SELECT RAISE(ABORT,'test publication failure'); END"); err != nil {
		t.Fatal(err)
	}
	r, err = s.EnsureOntologyReport(ontCtx, "", 0, 8)
	if !errors.Is(err, ErrOntologyCompile) || !strings.Contains(err.Error(), "test publication failure") || r.Revision != 0 {
		t.Fatalf("publication failure mislabeled current: %+v %v", r, err)
	}
	if _, err := s.db.Exec("DROP TRIGGER fail_local_update"); err != nil {
		t.Fatal(err)
	}
	if r, err = s.EnsureOntologyReport(ontCtx, "New", 0, 8); err != nil || r.Status != "concept" || r.Revision != 2 {
		t.Fatalf("retry: %+v, %v", r, err)
	}
}

func TestLazyLocalConcurrentMissCompilesOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "glyph.db")
	stores := []*Store{}
	for range 4 {
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		stores = append(stores, s)
	}
	localSource(t, stores[0], "g-a", "concept", "Initial", "The original state.")
	var count atomic.Int64
	compile := func(ctx context.Context, corpus string, inputs []ontology.LocalSource) (ontology.LocalIndex, error) {
		count.Add(1)
		time.Sleep(15 * time.Millisecond)
		return ontology.CompileLocal(ctx, corpus, inputs)
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, s := range stores {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			r, err := s.ensureOntologyReport(ontCtx, "Initial", 0, 8, compile)
			if err != nil || r.Revision != 1 || r.Detail == nil {
				t.Errorf("parallel ensure: %+v %v", r, err)
			}
		}()
	}
	close(start)
	wg.Wait()
	if n := count.Load(); n != 1 {
		t.Fatalf("compiled %d times", n)
	}
}

func TestLazyLocalPreservesV3ImportAndReviews(t *testing.T) {
	// Use a real v3 migration ledger/store as shipped, then upgrade.
	path := filepath.Join(t.TempDir(), "glyph.db")
	rawDB := openRawDB(t, path)
	applyThrough(t, rawDB, 3)
	v3 := &Store{db: rawDB}
	localSource(t, v3, "g-a", "concept", "Raw title", "Some authored text.")
	localSource(t, v3, "g-b", "concept", "Other", "A second concept.")
	localSource(t, v3, "g-c", "concept", "Unduplicated", "A third concept.")
	p := exportFor(t, v3)
	for _, src := range inventoryFor(t, v3, "", 3).Sources[:2] {
		p.Sources = append(p.Sources, src.SourceStamp)
	}
	p.Concepts = []ontology.Concept{
		{ID: "c-curated", Terms: ontology.Terms{Name: "Curated", Scope: "Import", Definition: "Imported definition.", Aliases: []string{}}, Evidence: ontology.Evidence{Provenance: "inferred", Sources: []string{"g-a"}}},
		{ID: "c-other", Terms: ontology.Terms{Name: "Curated Other", Scope: "Import", Definition: "Another imported definition.", Aliases: []string{}}, Evidence: ontology.Evidence{Provenance: "asserted", Sources: []string{"g-b"}}},
	}
	p.Relations = []ontology.Relation{{From: "c-curated", To: "c-other", Kind: "depends-on", Evidence: ontology.Evidence{Provenance: "inferred", Sources: []string{"g-a", "g-b"}}}}
	p.Corrections = []ontology.Correction{{ID: "c-curated", Terms: ontology.Terms{Name: "Reviewed Name", Scope: "Review", Definition: "Reviewed wording.", Aliases: []string{"reviewed"}}, Reason: "A retained decision."}}
	p.RejectedMerges = []ontology.RejectedMerge{{A: "c-curated", B: "c-other", Reason: "Distinct meanings."}}
	attempt(t, v3, p, true, false, "")
	before := encodeProposal(t, exportFor(t, v3))
	if err := v3.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	r, err := s.EnsureOntologyReport(ontCtx, "", 0, 8)
	if err != nil || r.ImportedRevision != 1 || r.ImportedFreshness != "current" || r.Concepts.Total != 3 {
		t.Fatalf("import precedence after v3 upgrade: %+v %v", r, err)
	}
	if r.Concepts.Items[2].ID != "c-local-g-c" {
		t.Fatalf("missing unsuppressed local concept: %+v", r.Concepts)
	}
	updated := "A significantly different source."
	if _, _, err = s.AmendGlyph("g-a", GlyphPatch{Body: &updated}); err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteGlyph("g-b"); err != nil {
		t.Fatal(err)
	}
	r, err = s.EnsureOntologyReport(ontCtx, "reviewed", 0, 8)
	d := r.Detail
	if err != nil || r.Freshness != "current" || r.Revision != 2 || r.ImportedFreshness != "stale" || d == nil ||
		d.Origin != ontology.ImportedSemantic || d.Provenance != "reviewed" || d.SourceProvenance != "inferred" || d.Definition != "Reviewed wording." ||
		d.Sources.Items[0].Status != "changed" || d.RejectedMerges.Total != 1 || d.Relations.Items[0].Sources.Items[1].Status != "deleted" {
		t.Fatalf("imported evidence lost/revalidated: %+v, detail=%+v, %v", r, d, err)
	}
	if after := encodeProposal(t, exportFor(t, s)); !bytes.Equal(before, after) {
		t.Fatal("automatic refresh modified import")
	}
	if r, err = s.EnsureOntologyReport(ontCtx, "c-local-g-a", 0, 8); err != nil || r.Status != "not_found" {
		t.Fatalf("suppressed local duplicate: %+v %v", r, err)
	}
}

func TestLazyLocalCannotPublishAgainstLaterSource(t *testing.T) {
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
	localSource(t, a, "g-a", "concept", "Term", "Original.")
	entered, release := make(chan struct{}), make(chan struct{})
	compile := func(ctx context.Context, corpus string, sources []ontology.LocalSource) (ontology.LocalIndex, error) {
		close(entered)
		<-release
		return ontology.CompileLocal(ctx, corpus, sources)
	}
	type answer struct {
		report ontology.Report
		err    error
	}
	got := make(chan answer, 1)
	go func() { r, e := a.ensureOntologyReport(ontCtx, "Term", 0, 8, compile); got <- answer{r, e} }()
	select {
	case <-entered:
	case early := <-got:
		t.Fatalf("compiler not entered: %+v", early)
	case <-time.After(time.Second):
		t.Fatal("compiler did not start")
	}
	if _, err := b.db.Exec("PRAGMA busy_timeout=40"); err != nil {
		close(release)
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Millisecond)
	defer cancel()
	// A separate SQLite writer cannot advance the clock while the observed
	// corpus is being compiled. Use a context timeout rather than sleep/race
	// assumptions; SQLite may return BUSY or the context's deadline error.
	_, writeErr := b.db.ExecContext(ctx, "UPDATE glyphs SET body='Changed.' WHERE id='g-a'")
	close(release)
	first := <-got
	if writeErr == nil {
		t.Fatal("source mutation escaped transaction boundary")
	}
	if first.err != nil || first.report.Detail == nil || first.report.Detail.SourceExcerpt != "Original." || first.report.Revision != 1 {
		t.Fatalf("first result not against original inputs: %+v", first)
	}
	newBody := "Changed."
	if _, _, err := b.AmendGlyph("g-a", GlyphPatch{Body: &newBody}); err != nil {
		t.Fatal(err)
	}
	r, err := a.EnsureOntologyReport(ontCtx, "Term", 0, 8)
	if err != nil || r.Revision != 2 || r.Detail == nil || r.Detail.SourceExcerpt != newBody {
		t.Fatalf("second result: %+v %v", r, err)
	}
}
