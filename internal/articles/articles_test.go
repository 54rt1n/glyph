package articles

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/54rt1n/glyph/internal/embed"
)

func fixture(path, txt string) Input {
	return Input{Source: Source{Path: path, Status: "ready"}, Text: txt}
}
func extractionIndex(t *testing.T, sources []Input, p ModelProfile, old Index) Index {
	t.Helper()
	m := map[string]Extraction{}
	for _, s := range sources {
		m[s.Path] = Extract(s)
	}
	x, err := Reconcile(t.Context(), sources, m, p, old)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func TestExtractionLocatorsBoilerplateAndPlainProse(t *testing.T) {
	in := fixture("articles/excerpt.md", "---\ntitle: dangerous boilerplate phrase\n---\n# Prisoner's coordination\n\n## Table of contents\n[Fake mapped topic](elsewhere.md)\n\n## Fault tolerance\nA voting rule handles faults.\nThe voting rule serves independently.\n\n```text\nprivate tokens private tokens\n```\n<!--\nsecret navigation secret navigation\n-->\nOperators call it known as \"quorum token\".\n\nThe and with the and with.\n")
	x := Extract(in)
	if x.Title != "Prisoner's coordination" {
		t.Fatal(x.Title)
	}
	found := map[string]Phrase{}
	for _, p := range x.Phrases {
		if strings.Contains(p.Key, "private tokens") || strings.Contains(p.Key, "secret navigation") || strings.Contains(p.Key, "boilerplate") ||
			strings.Contains(p.Key, "mapped topic") || p.Key == "the and" {
			t.Fatalf("boilerplate leaked: %+v", p)
		}
		found[p.Key] = p
	}
	p, ok := found["voting rule"]
	if !ok || p.Evidence.LineStart != 10 || p.Evidence.LineEnd != 10 || p.Evidence.Paragraph == 0 ||
		p.Evidence.Excerpt != "A voting rule handles faults." {
		t.Fatalf("plain prose extraction: %+v", p)
	}
	if p := found["quorum token"]; p.Evidence.Kind != "introduced" {
		t.Fatalf("explicit phrase: %+v", p)
	}
	lines := strings.Split(in.Text, "\n")
	for _, p := range x.Phrases {
		e := p.Evidence
		if e.Excerpt != lines[e.LineStart-1][e.ByteStart-1:e.ByteEnd-1] {
			t.Fatalf("invalid byte locator: %+v", e)
		}
	}
}

func TestReconcileContextTopicsAndBounds(t *testing.T) {
	in := []Input{
		fixture("a.txt", "A decision tree chooses actions.\nA decision tree uses branches.\nAn access token grants permissions.\nThe access token expires."),
		fixture("b.txt", "A decision tree describes a plant taxonomy.\nThis decision tree preserves a plant distinction."),
		fixture("c.txt", "An access token is shown in the demonstration."),
	}
	x := extractionIndex(t, in, ModelProfile{}, Index{})
	a := x.Report(1, "articles", "", 0, 8)
	if a.Articles.Items[0].Topics.Total != 2 || len(x.Topics) != 2 || a.Processed != 3 {
		t.Fatalf("expected multi-label exact groups: %+v", a)
	}
	q := x.Report(1, "show", "decision tree", 0, 8)
	if q.Status != "candidate" || q.Detail.Evidence.Total != 2 || q.Detail.Contexts == "" ||
		!strings.Contains(q.Detail.Evidence.Items[0].Excerpt, "chooses") ||
		!strings.Contains(q.Detail.Evidence.Items[1].Excerpt, "taxonomy") {
		t.Fatalf("same-name contexts collapsed: %+v", q.Detail)
	}
	if x.SimilarityMode != "lexical" {
		t.Fatal(x.SimilarityMode)
	}
	if !reflect.DeepEqual(x, extractionIndex(t, in, ModelProfile{}, Index{})) {
		t.Fatal("nondeterministic reconciliation")
	}
	if sub := x.Report(1, "overview", "", 0, 1); sub.NextOffset == nil || len(sub.Candidates.Items) != 1 {
		t.Fatalf("unbounded overview %+v", sub)
	}
	large := []Input{}
	for i := range 12 {
		var b strings.Builder
		for j := range 50 {
			fmt.Fprintf(&b, "## %s %s\n\n", syntheticWord(i), syntheticWord(j+12))
		}
		large = append(large, fixture(fmt.Sprintf("picked-%02d.md", i), b.String()))
	}
	for _, d := range large {
		if p := Extract(d); len(p.Phrases) != PerArticle || len(p.Matches) > maxMatches {
			t.Fatalf("per-doc bounds %+v", p)
		}
	}
	y := extractionIndex(t, large, ModelProfile{}, Index{})
	if len(y.Candidates) != MaxCandidates || len(y.Topics) > MaxTopics {
		t.Fatalf("corpus limits %+v", y)
	}
	for _, ns := range y.Neighbors {
		if len(ns) > MaxNeighbors {
			t.Fatal("neighbor overflow")
		}
	}
}

func syntheticWord(i int) string { return fmt.Sprintf("ter%c%c", rune('a'+i/26), rune('a'+i%26)) }

type fakeEmbed struct{ enc *int }

func (f fakeEmbed) Encode(string) ([]float32, error) { *f.enc++; return []float32{4, 1}, nil }
func (fakeEmbed) Model() string                      { return "model-a" }
func (fakeEmbed) Dims() int                          { return 2 }

func TestSimilarityFakeModelAndVectorReuse(t *testing.T) {
	in := []Input{fixture("a.md", "# Voting mechanism\n\n## Source inspection\n"), fixture("b.md", "# Counterfactual argument\n")}
	enc, loaded := 0, 0
	p := ModelProfile{Key: "assets-a", Model: "model-a", Load: func() (embed.Embedder, error) { loaded++; return fakeEmbed{&enc}, nil }}
	x := extractionIndex(t, in, p, Index{})
	if x.SimilarityMode != "embedding+lexical" || x.Vectors.Dims != 2 || loaded != 1 || enc != len(x.Candidates) {
		t.Fatalf("embedding run: %+v (%d/%d)", x, loaded, enc)
	}
	for _, hits := range x.Neighbors {
		if len(hits) > 0 && hits[0].Kind != "embedding_similarity" {
			t.Fatalf("nonembedding label %+v", hits)
		}
	}
	y := extractionIndex(t, in, p, x)
	if loaded != 1 || enc != len(x.Candidates) || !reflect.DeepEqual(x, y) {
		t.Fatal("vectors not reused")
	}
	p.Key = "assets-b"
	y = extractionIndex(t, in, p, x)
	if loaded != 2 || enc != len(x.Candidates)*2 || y.Vectors.Key == x.Vectors.Key {
		t.Fatal("model replacement reused old vectors")
	}
	p.Load = func() (embed.Embedder, error) { return nil, fmt.Errorf("unavailable") }
	p.Key = "missing"
	z, err := Reconcile(context.Background(), in, map[string]Extraction{in[0].Path: Extract(in[0]), in[1].Path: Extract(in[1])}, p, y)
	if err != nil || z.SimilarityMode != "lexical" || z.Vectors != nil {
		t.Fatalf("failed model did not use lexical fallback: %+v %v", z, err)
	}
}
