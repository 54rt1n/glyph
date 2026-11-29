package cli

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/54rt1n/glyph/internal/config"
	"github.com/54rt1n/glyph/internal/ontology"
	"github.com/54rt1n/glyph/internal/store"
	"github.com/54rt1n/glyph/internal/types"
)

func TestAuthoredTopicCLI(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	proj, err := config.Init(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(proj.ConfigPath(), []byte("invalid model config"), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(proj.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	longSummary := "Écoute " + strings.Repeat("界 research evidence ", 9) + "full-summary-end"
	longKind := "depends on " + strings.Repeat("観察 substrate ", 14) + "full-relation-end"
	gs := []types.Glyph{
		{ID: "g-a", Type: "concept", Summary: longSummary, Tags: []string{"memory", "control", "A2"}},
		{ID: "g-b", Type: "claim", Body: "\n \nFirst nonempty body line\nAnother line not in report.", Tags: []string{"memory", "research"}},
		{ID: "g-c", Type: "decision", Summary: "Choose durable local trace", Tags: []string{"memory", "decision"}},
		{ID: "g-d", Type: "note", Summary: "Note on recovery", Tags: []string{"memory", "proposal", "open-question"}},
		{ID: "g-e", Type: "question", Summary: "Question on coverage", Starred: true, Tags: []string{"memory", "control", "current"}},
		{ID: "g-u", Type: "note", Summary: "Unassigned glyph"},
	}
	for i := range gs {
		g := &gs[i]
		g.CreatedAt = time.Now()
		g.UpdatedAt = g.CreatedAt
		if err := s.CreateGlyph(g); err != nil {
			t.Fatal(err)
		}
	}
	e, err := s.CreateEdge("g-e", "g-a", longKind)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CreateEdge("g-u", "g-a", "points to"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.CreateEdge("g-a", "g-b", "contrasts with"); err != nil {
		t.Fatal(err)
	}
	s.Close()

	t.Setenv("GLYPH_FORMAT", "")
	run := func(args ...string) string {
		t.Helper()
		cmd := newOntologyCommand()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(args)
		if err := cmd.Execute(); err != nil {
			t.Fatalf("%v: %v (%s)", args, err, out.String())
		}
		return out.String()
	}
	// Explicit article registration still must not trigger article extraction
	// from the default authored view.
	if err := os.WriteFile("reference.md", []byte("# Source evidence\n"), 0600); err != nil {
		t.Fatal(err)
	}
	run("sources", "add", "reference.md")
	text := run("--tag", "memory")
	for _, needle := range []string{"TOPIC: memory (5)", "g-e [question] *", "g-a [concept]", "g-b [claim]",
		"g-c [decision]", "g-d [note]", "full-summary-end", "full-relation-end",
		"From g-e", "To   g-a", "First nonempty body line", "Explore links: glyph related"} {
		if !strings.Contains(text, needle) {
			t.Fatalf("missing %q: %s", needle, text)
		}
	}
	if strings.Index(text, "g-e [question]") > strings.Index(text, "g-a [concept]") ||
		strings.Contains(text, "Another line") || strings.Contains(text, "...") || strings.Contains(text, "c-local") {
		t.Fatal(text)
	}
	for _, line := range strings.Split(text, "\n") {
		if ontology.Width(line) > 100 {
			t.Fatalf("line too wide: %q", line)
		}
	}
	if show := run("show", "g-e"); !strings.Contains(show, "AUTHORED GLYPH") || !strings.Contains(show, "Read: glyph show g-e") {
		t.Fatal(show)
	}
	if d := run("--limit", "1"); !strings.Contains(d, "More: glyph ontology --limit 1 --offset 1") ||
		!strings.Contains(d, "6 batch/status tag names hidden") || strings.Contains(d, "TOPIC PREVIEWS (up to two glyphs each)\n  control") {
		t.Fatal(d)
	}
	t.Setenv("GLYPH_FORMAT", "json")
	parse := func(args ...string) store.TopicReport {
		t.Helper()
		var r store.TopicReport
		if err := json.Unmarshal([]byte(run(args...)), &r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := parse("--tag", "memory", "--limit", "2", "--connections", "1")
	if r.GlyphCount != 6 || r.LinkCount != 3 || r.EntryCount != 5 || len(r.Entries) != 2 ||
		r.Entries[0].ID != "g-e" || r.Entries[1].Summary != longSummary ||
		!slices.Equal(r.Entries[1].Tags, []string{"A2", "control", "memory"}) ||
		r.EligibleConnections != 3 || len(r.Connections) != 1 || r.Connections[0].ID != e.ID ||
		r.Connections[0].Kind != longKind || r.Connections[0].From.ID != "g-e" ||
		r.Connections[0].To.ID != "g-a" || r.NextOffset == nil || *r.NextOffset != 2 {
		t.Fatalf("JSON lost evidence, direction or paging: %+v", r)
	}
	// Paging counts only focused entries; relationship previews recompute
	// against that page rather than reusing the entry offset for edges.
	next := parse("--tag", "memory", "--limit", "2", "--offset", "2")
	last := parse("--tag", "memory", "--limit", "2", "--offset", "4")
	if next.Entries[0].ID != "g-b" || next.Entries[1].ID != "g-c" || next.EligibleConnections != 1 ||
		last.Entries[0].ID != "g-d" || last.NextOffset != nil {
		t.Fatalf("skipped or stranded glyphs: %+v %+v", next, last)
	}
	if focus := parse("--tag", "A2"); focus.EntryCount != 1 || focus.Focus.Tag != "A2" {
		t.Fatalf("hidden tag not addressable: %+v", focus)
	}
	if x := parse("--untagged"); x.EntryCount != 1 || x.Entries[0].ID != "g-u" {
		t.Fatalf("untagged: %+v", x)
	}
	all := parse("--all-tags", "--limit", "50", "--connections", "0")
	if all.HiddenTagCount != 0 || all.TopicCount != 8 || len(all.Connections) != 0 ||
		all.Topics[0].Tag != "memory" || all.Topics[1].Tag != "control" || all.Topics[2].Tag != "A2" {
		t.Fatalf("tag directory: %+v", all)
	}

	raw, err := sql.Open("sqlite", proj.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	var generated int
	if err = raw.QueryRow("SELECT (SELECT count(*) FROM ontology_local_cache)+(SELECT count(*) FROM ontology_article_index)").Scan(&generated); err != nil || generated != 0 {
		t.Fatalf("author views triggered compilation: %d %v", generated, err)
	}
	s, err = store.Open(proj.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	title := "Changed authored summary"
	if _, _, err = s.AmendGlyph("g-e", store.GlyphPatch{Summary: &title, AddTags: []string{"runtime pattern"}}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	focus := parse("--tag", "runtime pattern")
	if focus.EntryCount != 1 || focus.Entries[0].Summary != title {
		t.Fatalf("authored change not visible: %+v", focus)
	}
}

func TestAuthoredTopicNoTagsPreviewContinues(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	p, err := config.Init(dir)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(p.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"g-1", "g-2", "g-3"} {
		if err = st.CreateGlyph(&types.Glyph{ID: id, Body: "A note", Type: "note", CreatedAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	st.Close()
	cmd := newOntologyCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{})
	t.Setenv("GLYPH_FORMAT", "")
	if err = cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "3 untagged glyphs: glyph ontology --untagged") ||
		!strings.Contains(out.String(), "untagged - 2 of 3") {
		t.Fatal(out.String())
	}
}
