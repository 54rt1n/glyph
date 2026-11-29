package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/54rt1n/glyph/internal/config"
	"github.com/54rt1n/glyph/internal/ontology"
	"github.com/54rt1n/glyph/internal/store"
	"github.com/54rt1n/glyph/internal/types"
)

func TestOntologyCLIRenderAndNoModel(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	p, err := config.Init(dir)
	if err != nil {
		t.Fatal(err)
	}
	// An unusable settings file must not affect the ontology path.
	if err := os.WriteFile(p.ConfigPath(), []byte("not model config"), 0600); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(p.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"g-a", "g-b"} {
		now := time.Now()
		if err := st.CreateGlyph(&types.Glyph{ID: id, Body: "Authored evidence.", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	st.Close()

	run := func(input string, args ...string) (string, error) {
		t.Helper()
		var out bytes.Buffer
		cmd := newOntologyCommand()
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetIn(strings.NewReader(input))
		cmd.SetArgs(args)
		err := cmd.Execute()
		return out.String(), err
	}
	ok := func(input string, args ...string) string {
		t.Helper()
		out, err := run(input, args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	t.Setenv("GLYPH_FORMAT", "")
	if out := ok("", "--view", "concepts"); !strings.Contains(out, "No concepts extracted") {
		t.Fatalf("first report: %s", out)
	}
	var inv store.OntologyInventory
	if err := json.Unmarshal([]byte(ok("", "inventory", "--body")), &inv); err != nil || len(inv.Sources) != 2 {
		t.Fatalf("inventory: %+v %v", inv, err)
	}
	proposal := ontology.Empty(inv.Corpus)
	for _, src := range inv.Sources {
		proposal.Sources = append(proposal.Sources, src.SourceStamp)
	}
	for _, id := range []string{"c-a", "c-b"} {
		proposal.Concepts = append(proposal.Concepts, ontology.Concept{
			ID: id, Terms: ontology.Terms{Name: "Name " + id, Scope: "Résumé", Definition: "A grounded, scoped concept.", Aliases: []string{"term"}},
			Evidence: ontology.Evidence{Provenance: "asserted", Sources: []string{"g-a", "g-b"}},
		})
	}
	raw, err := json.Marshal(proposal)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "draft.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if out := ok("", "validate", "draft.json"); !strings.Contains(out, "valid | base revision 0") {
		t.Fatal(out)
	}
	if out := ok(string(raw), "apply", "-"); !strings.Contains(out, "applied | revision 1") {
		t.Fatal(out)
	}
	ascii := ok("", "--view", "concepts", "--limit", "1")
	if again := ok("", "--view", "concepts", "--limit", "1"); ascii != again {
		t.Fatal("non-deterministic ASCII")
	}
	if strings.Contains(ascii, "Name c-b") || !strings.Contains(ascii, "1-1 of 2") || !strings.Contains(ascii, "Résumé") {
		t.Fatalf("ASCII limit/render: %s", ascii)
	}
	if text := ok("", "show", "term"); !strings.Contains(text, "AMBIGUOUS:") {
		t.Fatal(text)
	}
	if text := ok("", "show", "c-a", "--limit", "1"); strings.Contains(text, "g-b [current]") || !strings.Contains(text, "g-a [current]") {
		t.Fatal(text)
	}
	if _, err := run("", "show", "unknown"); err == nil {
		t.Fatal("unknown concept accepted")
	}
	if _, err := run("", "--limit", "51"); err == nil {
		t.Fatal("oversized report accepted")
	}

	t.Setenv("GLYPH_FORMAT", "json")
	var report ontology.Report
	out := ok("", "show", "c-a", "--limit", "1", "--offset", "1")
	if err := json.Unmarshal([]byte(out), &report); err != nil || report.Detail == nil || report.Detail.Scope != "Résumé" ||
		report.Detail.Sources.Total != 2 || len(report.Detail.Sources.Items) != 1 || report.Detail.Sources.Items[0].ID != "g-b" {
		t.Fatalf("JSON detail: %s (%v)", out, err)
	}
}

func TestOntologyUXSnapshots(t *testing.T) {
	p := ontology.Empty("snapshot")
	for _, id := range []string{"g-a", "g-b", "g-z"} {
		p.Sources = append(p.Sources, ontology.SourceStamp{ID: id, Fingerprint: "same"})
	}
	p.Concepts = []ontology.Concept{
		{ID: "c-a", Terms: ontology.Terms{Name: "Zugriff", Scope: "Navigation", Definition: "Read a source", Aliases: []string{"lookup"}}, Evidence: ontology.Evidence{Provenance: "asserted", Sources: []string{"g-a"}}},
		{ID: "c-mid", Terms: ontology.Terms{Name: "Mémoire", Scope: "Connaissances persistantes", Definition: strings.Repeat("Une définition ancrée dans une source, sans garantir la vérité. ", 4), Aliases: []string{"lookup", "mémo"}}, Evidence: ontology.Evidence{Provenance: "inferred", Sources: []string{"g-a", "g-b", "g-z"}}},
		{ID: "c-z", Terms: ontology.Terms{Name: "Aperçu", Scope: "Résumé", Definition: "A preview"}, Evidence: ontology.Evidence{Provenance: "asserted", Sources: []string{"g-b"}}},
	}
	p.Relations = []ontology.Relation{
		{From: "c-mid", To: "c-a", Kind: "depends-on", Evidence: ontology.Evidence{Provenance: "inferred", Sources: []string{"g-a", "g-b", "g-z"}}},
		{From: "c-z", To: "c-mid", Kind: "related-to", Evidence: ontology.Evidence{Provenance: "asserted", Sources: []string{"g-b"}}},
	}
	for _, tc := range []struct {
		name, query   string
		rev           int64
		offset, limit int
	}{
		{"missing", "", 0, 0, 8}, {"empty", "", 1, 0, 8}, {"overview-page", "", 2, 0, 2}, {"overview-end", "", 2, 2, 2},
		{"ambiguity", "lookup", 2, 0, 1}, {"detail", "c-mid", 2, 0, 2}, {"stale", "c-mid", 2, 0, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proposal, corpus := p, p.Corpus
			live := map[string]string{"g-a": "same", "g-b": "same", "g-z": "same"}
			if tc.name == "missing" || tc.name == "empty" {
				proposal = ontology.Empty(corpus)
			}
			if tc.name == "stale" {
				corpus = "changed"
				delete(live, "g-z")
				live["g-a"] = "new"
				live["g-new"] = "new"
			}
			r := ontology.BuildReport(proposal, tc.rev, corpus, len(live), live, tc.query, tc.offset, tc.limit)
			if r.Detail != nil {
				for i := range r.Detail.Sources.Items {
					s := &r.Detail.Sources.Items[i]
					if s.Status == "deleted" {
						continue
					}
					s.CurrentSummary = "Résumé " + strings.Repeat("超長い ", 22) + "\x1b[31m"
				}
			}
			var b bytes.Buffer
			printOntology(&b, r)
			for _, line := range strings.Split(b.String(), "\n") {
				if ontology.Width(line) > 100 {
					t.Fatalf("line too wide for fixture: %q", line)
				}
			}
			if strings.ContainsRune(b.String(), '\x1b') {
				t.Fatal("terminal escape leaked")
			}
			path := filepath.Join("testdata", "ontology-"+tc.name+".golden")
			if os.Getenv("UPDATE_ONTOLOGY_GOLDEN") == "1" {
				if err := os.WriteFile(path, b.Bytes(), 0644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(want, b.Bytes()) {
				t.Fatalf("want:\n%s\ngot:\n%s", want, b.Bytes())
			}
		})
	}
}

func TestOntologyJSONErrorProcess(t *testing.T) {
	if os.Getenv("GLYPH_ONTOLOGY_TEST_PROCESS") != "1" {
		return
	}
	for i, arg := range os.Args {
		if arg == "--" {
			os.Args = append([]string{"glyph"}, os.Args[i+1:]...)
			os.Exit(Execute())
		}
	}
	t.Fatal("missing process arguments")
}

func TestOntologyJSONErrors(t *testing.T) {
	dir := t.TempDir()
	p, err := config.Init(dir)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(p.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	proposal, err := st.ExportOntology(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(proposal)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ApplyOntology(t.Context(), bytes.NewReader(raw), false, false); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		code string
		args []string
	}{
		{"unknown_concept", []string{"ontology", "show", "c-missing", "--json"}},
		{"invalid_arguments", []string{"ontology", "--bogus", "--json"}},
		{"invalid_arguments", []string{"--json", "ontology", "show"}},
		{"io_error", []string{"--json", "ontology", "apply", "missing.json"}},
		{"invalid_payload", []string{"--json", "ontology", "validate", "-"}},
	} {
		t.Run(tc.code, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestOntologyJSONErrorProcess$", "--"}, tc.args...)...)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "GLYPH_ONTOLOGY_TEST_PROCESS=1", "GLYPH_FORMAT=")
			cmd.Stdin = strings.NewReader("{}")
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 1 || stderr.Len() != 0 {
				t.Fatalf("err=%v, stdout=%q, stderr=%q", err, out, stderr.String())
			}
			var response struct {
				Status string `json:"status"`
				Error  struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal(out, &response); err != nil || response.Status != "error" || response.Error.Code != tc.code || response.Error.Message == "" {
				t.Fatalf("not a single diagnostic object: %s; %v", out, err)
			}
		})
	}
}

func TestOntologyCLIFirstShowWithoutImport(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	project, err := config.Init(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(project.ConfigPath(), []byte("unusable model settings"), 0600); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(project.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err = st.CreateGlyph(&types.Glyph{ID: "g-e", Type: "note", Body: "Concept: Écoute\nUn extrait rédigé.", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err = st.Close(); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		c := newOntologyCommand()
		c.SetArgs(args)
		c.SetOut(&out)
		if err := c.Execute(); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	t.Setenv("GLYPH_FORMAT", "")
	text := run("show", "écoute")
	if !strings.Contains(text, "c-local-g-e [authored concept]") || !strings.Contains(text, "Source excerpt: Un extrait rédigé.") {
		t.Fatalf("first show failed local generation: %s", text)
	}
	t.Setenv("GLYPH_FORMAT", "json")
	var r ontology.Report
	if err := json.Unmarshal([]byte(run("show", "c-local-g-e")), &r); err != nil || r.Revision != 1 ||
		r.ImportedRevision != 0 || r.Detail == nil || r.Detail.Origin != ontology.LocalAuthoredConcept ||
		r.Detail.SourceExcerpt != "Un extrait rédigé." || r.Detail.Definition != "" {
		t.Fatalf("local JSON report: %+v %v", r, err)
	}
	var p ontology.Proposal
	if err := json.Unmarshal([]byte(run("export")), &p); err != nil || p.BaseRevision == nil ||
		*p.BaseRevision != 0 || len(p.Concepts) != 0 {
		t.Fatalf("local cache leaked into import template: %+v %v", p, err)
	}
}
