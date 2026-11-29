package store

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/54rt1n/glyph/internal/articles"
	"github.com/54rt1n/glyph/internal/config"
	"github.com/54rt1n/glyph/internal/ontology"
)

func articleFile(t *testing.T, root, path, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, path), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestArticleLazyExtractionAndInvalidation(t *testing.T) {
	root := t.TempDir()
	s := testStore(t)
	a, b := "a.md", "b.txt"
	initial := "# Stable voting rule\n\n## Amber label\n"
	changed := "# Stable voting rule\n\n## Azure label\n"
	if len(initial) != len(changed) {
		t.Fatal("fixture must preserve size")
	}
	articleFile(t, root, a, initial)
	articleFile(t, root, b, "A stable voting rule is useful.\nThis voting rule can be inspected.")
	if err := s.ChangeArticleSources(t.Context(), []string{b, a}, true); err != nil {
		t.Fatal(err)
	}
	paths, err := s.ArticlePaths(t.Context())
	if err != nil || !reflect.DeepEqual(paths, []string{a, b}) {
		t.Fatalf("registry: %v %v", paths, err)
	}
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM ontology_article_extraction").Scan(&n); err != nil || n != 0 {
		t.Fatalf("registration compiled: %d %v", n, err)
	}
	if _, _, err := s.ListGlyphs(ListFilter{}); err != nil {
		t.Fatal(err)
	}

	calls := map[string]int{}
	extract := func(in articles.Input) articles.Extraction { calls[in.Path]++; return articles.Extract(in) }
	key := "no-model"
	model := func() articles.ModelProfile { return articles.ModelProfile{Key: key} }
	run := func(want int64) *articles.Index {
		t.Helper()
		x, r, err := s.ensureArticles(t.Context(), root, extract, model)
		if err != nil || r != want {
			t.Fatalf("wanted rev %d, got %d, %v", want, r, err)
		}
		return x
	}
	first := run(1)
	second := run(1)
	if len(first.Candidates) < 2 || !reflect.DeepEqual(first, second) || calls[a] != 1 || calls[b] != 1 {
		t.Fatalf("warm extraction: %v", calls)
	}
	info, err := os.Stat(filepath.Join(root, a))
	if err != nil {
		t.Fatal(err)
	}
	articleFile(t, root, a, changed)
	if err = os.Chtimes(filepath.Join(root, a), info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	x := run(2)
	if calls[a] != 2 || calls[b] != 1 || x.Report(2, "show", "Azure label", 0, 8).Detail == nil ||
		first.Report(1, "show", "stable voting rule", 0, 8).Detail.ID != x.Report(2, "show", "stable voting rule", 0, 8).Detail.ID {
		t.Fatalf("same metadata edit or stable ID failed: %v", calls)
	}
	key = "new-model-config"
	run(3)
	if calls[a] != 2 || calls[b] != 1 {
		t.Fatalf("changed model re-extracted text: %v", calls)
	}
	if _, err := s.db.Exec("UPDATE ontology_article_extraction SET compiler_version=0; UPDATE ontology_article_index SET manifest='old-version'"); err != nil {
		t.Fatal(err)
	}
	run(4)
	if calls[a] != 3 || calls[b] != 2 {
		t.Fatalf("compiler didn't invalidate: %v", calls)
	}
	if err := os.Remove(filepath.Join(root, b)); err != nil {
		t.Fatal(err)
	}
	r := run(5).Report(5, "articles", "", 0, 8)
	if r.Processed != 1 || r.Registered != 2 || r.SourceIssues.Items[0].Status != "missing" || calls[a] != 3 || calls[b] != 2 {
		t.Fatalf("deleted source processed: %+v (%v)", r, calls)
	}
	if err := s.ChangeArticleSources(t.Context(), []string{b}, false); err != nil {
		t.Fatal(err)
	}
	if x := run(6); len(x.Articles) != 1 || calls[a] != 3 {
		t.Fatalf("remove retained source %v", x.Articles)
	}
	if err := s.ChangeArticleSources(t.Context(), []string{a}, false); err != nil {
		t.Fatal(err)
	}
	if x := run(0); x != nil {
		t.Fatal("article layer was not removed")
	}
	if _, err := os.Stat(filepath.Join(root, a)); err != nil {
		t.Fatalf("unregister deleted file: %v", err)
	}
}

func TestArticlePublicationFailureAndConcurrentChange(t *testing.T) {
	root := t.TempDir()
	db := filepath.Join(root, "glyph.db")
	s, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	peer, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	articleFile(t, root, "a.md", "# Feedback delays\n")
	articleFile(t, root, "b.md", "# Feedback loops\n")
	articleFile(t, root, "c.md", "# Feedback tools\n")
	if err := s.ChangeArticleSources(t.Context(), []string{"a.md"}, true); err != nil {
		t.Fatal(err)
	}
	model := func() articles.ModelProfile { return articles.ModelProfile{Key: "none"} }
	var once sync.Once
	_, rev, err := s.ensureArticles(t.Context(), root, func(in articles.Input) articles.Extraction {
		once.Do(func() {
			// This must complete during extraction. With a leaked writer
			// transaction the peer could not change the registration.
			if err := peer.ChangeArticleSources(t.Context(), []string{"b.md"}, true); err != nil {
				t.Fatal(err)
			}
			articleFile(t, root, "a.md", "# Updated feedback\n")
		})
		return articles.Extract(in)
	}, model)
	if err != nil || rev != 1 {
		t.Fatalf("conflict retry: %d %v", rev, err)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM ontology_article_extraction").Scan(&rev); err != nil || rev != 2 {
		t.Fatalf("didn't publish new registry snapshot")
	}
	if _, err := s.db.Exec("CREATE TRIGGER bad_article_update BEFORE UPDATE ON ontology_article_index BEGIN SELECT RAISE(ABORT,'reject refresh'); END"); err != nil {
		t.Fatal(err)
	}
	articleFile(t, root, "b.md", "# Secondary feedback topic\n")
	x, rev, err := s.ensureArticles(t.Context(), root, articles.Extract, model)
	if err == nil || x != nil || rev != 0 || !strings.Contains(err.Error(), "reject refresh") {
		t.Fatalf("failure surfaced old results: %v %d %v", x, rev, err)
	}
	if _, err := s.db.Exec("DROP TRIGGER bad_article_update"); err != nil {
		t.Fatal(err)
	}
	x, rev, err = s.ensureArticles(t.Context(), root, articles.Extract, model)
	if err != nil || rev != 2 || x.Report(rev, "show", "secondary feedback topic", 0, 8).Detail == nil {
		t.Fatalf("retry did not recover: %d %v", rev, err)
	}

	if err := s.ChangeArticleSources(t.Context(), []string{"c.md"}, true); err != nil {
		t.Fatal(err)
	}
	start, errs := make(chan struct{}), make(chan error, 2)
	for _, st := range []*Store{s, peer} {
		go func() {
			<-start
			_, rev, err := st.ensureArticles(t.Context(), root, articles.Extract, model)
			if err == nil && rev != 3 {
				err = fmt.Errorf("unexpected concurrent rev %d", rev)
			}
			errs <- err
		}()
	}
	close(start)
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
}

func TestArticleV4MigrationKeepsReviewedLayer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "glyph.db")
	raw := openRawDB(t, path)
	applyThrough(t, raw, 4)
	old := &Store{db: raw}
	p := initialProposal(t, old)
	p.Corrections = append(p.Corrections, ontology.Correction{ID: p.Concepts[0].ID, Terms: p.Concepts[0].Terms, Reason: "Retain editorial decision."})
	attempt(t, old, p, true, false, "")
	want := encodeProposal(t, exportFor(t, old))
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	root := t.TempDir()
	articleFile(t, root, "a.md", "# Reading passages")
	if err = s.ChangeArticleSources(t.Context(), []string{"a.md"}, true); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.EnsureArticles(t.Context(), config.Project{Root: root, Dir: root}); err != nil {
		t.Fatal(err)
	}
	if got := encodeProposal(t, exportFor(t, s)); !reflect.DeepEqual(want, got) {
		t.Fatal("article publication changed reviewed import")
	}
}

func TestArticleRegistryLimitIsAtomic(t *testing.T) {
	s := testStore(t)
	paths := []string{}
	for i := range articles.MaxSources + 1 {
		paths = append(paths, fmt.Sprintf("source-%d.md", i))
	}
	if err := s.ChangeArticleSources(t.Context(), paths, true); err == nil {
		t.Fatal("exceeded registry max")
	}
	got, err := s.ArticlePaths(t.Context())
	if err != nil || len(got) != 0 {
		t.Fatalf("partial registration: %v %v", got, err)
	}
}
