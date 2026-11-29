package cli

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/54rt1n/glyph/internal/articles"
	"github.com/54rt1n/glyph/internal/config"
)

func TestArticleCLIEndToEnd(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	proj, err := config.Init(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GLYPH_FORMAT", "")
	settings := []byte(`{"model":"not-installed","future_setting":{"keep":true}}`)
	if err := os.WriteFile(proj.ConfigPath(), settings, 0600); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{
		"a.md":  "# Voting rules\n\nA voting rule shares evidence.\nThe voting rule groups options.\n",
		"b.txt": "A voting rule allows debate.\nThe voting rule keeps reasons visible.\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, path), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(args ...string) (string, error) {
		t.Helper()
		var out bytes.Buffer
		c := newOntologyCommand()
		c.SetArgs(args)
		c.SetOut(&out)
		c.SetErr(&out)
		err := c.Execute()
		return out.String(), err
	}
	ok := func(args ...string) string {
		t.Helper()
		out, err := run(args...)
		if err != nil {
			t.Fatalf("%v: %v (%s)", args, err, out)
		}
		return out
	}
	ok("sources", "add", "a.md", "b.txt")
	if out := ok("sources", "list"); !strings.Contains(out, "a.md [ready]") || !strings.Contains(out, "not compiled here") {
		t.Fatal(out)
	}
	db, err := sql.Open("sqlite", proj.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow("SELECT count(*) FROM ontology_article_index").Scan(&n); err != nil || n != 0 {
		t.Fatalf("registration compiled (%d): %v", n, err)
	}
	if _, err := run("sources", "add", "../outside.md"); err == nil {
		t.Fatal("accepted escaping path")
	}
	if _, err := run("sources", "add", "bad.pdf"); err == nil {
		t.Fatal("accepted unsupported extension")
	}

	first := ok("--limit", "1")
	if !strings.Contains(first, "ARTICLE TERM CANDIDATES (1-1 of") ||
		!strings.Contains(first, "CROSS-ARTICLE SHARED WORDING (1)") ||
		!strings.Contains(first, "More: glyph ontology --view concepts --limit 1 --offset 1") || first != ok("--limit", "1") {
		t.Fatalf("unstable article overview: %s", first)
	}
	plain := ok("show", "voting rule", "--limit", "1")
	if !strings.Contains(plain, "a.md:3-3") || strings.Contains(plain, "b.txt:") || !strings.Contains(plain, "shared wording") {
		t.Fatal(plain)
	}
	t.Setenv("GLYPH_FORMAT", "json")
	var r articles.Report
	if err := json.Unmarshal([]byte(ok("show", "voting rule", "--limit", "1", "--offset", "1")), &r); err != nil || r.Status != "candidate" ||
		r.Detail.Evidence.Total != 2 || r.Detail.Evidence.Items[0].Path != "b.txt" || r.Detail.Evidence.Items[0].Excerpt != "A voting rule allows debate." {
		t.Fatalf("bad bounded JSON: %+v %v", r, err)
	}
	var listing articles.Report
	if err := json.Unmarshal([]byte(ok("articles")), &listing); err != nil || listing.Articles.Total != 2 || listing.Articles.Items[0].SharedTopics.Total != 1 {
		t.Fatalf("bad classification: %+v %v", listing, err)
	}
	if err := os.Remove(filepath.Join(dir, "b.txt")); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(ok("articles")), &listing); err != nil || listing.Processed != 1 || listing.SourceIssues.Items[0].Status != "missing" {
		t.Fatalf("read an unavailable source: %+v %v", listing, err)
	}
	ok("sources", "remove", "a.md", "b.txt")
	if _, err := os.Stat(filepath.Join(dir, "a.md")); err != nil {
		t.Fatalf("unregister removed source: %v", err)
	}
	if got, err := os.ReadFile(proj.ConfigPath()); err != nil || !bytes.Equal(got, settings) {
		t.Fatalf("registration overwrote settings: %q %v", got, err)
	}
}

func TestTermCorrectionCLIShowsQualifiedEvidence(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if _, err := config.Init(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GLYPH_FORMAT", "")
	body := "# Deployment\n\n| Facility | What it does not establish |\n| --- | --- |\n| Entry tokens | Does not establish identity |\n"
	if err := os.WriteFile(filepath.Join(dir, "deployment.md"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		t.Helper()
		c := newOntologyCommand()
		var w bytes.Buffer
		c.SetOut(&w)
		c.SetErr(&w)
		c.SetArgs(args)
		if err := c.Execute(); err != nil {
			t.Fatalf("%v: %v (%s)", args, err, w.String())
		}
		return w.String()
	}
	run("sources", "add", "deployment.md")
	text := run("show", "entry tokens")
	if !strings.Contains(text, "QUALIFIED SOURCE ROWS (not asserted claims)") ||
		!strings.Contains(text, "What it does not establish [header line 3; cell line 5]") ||
		!strings.Contains(text, "Does not establish identity") {
		t.Fatal(text)
	}
	t.Setenv("GLYPH_FORMAT", "json")
	var r articles.Report
	if err := json.Unmarshal([]byte(run("show", "entry tokens")), &r); err != nil || r.Detail == nil ||
		r.Detail.QualifiedRows.Total != 1 || r.Detail.Ranking.Total != 1 || r.Relations.Total != 0 {
		t.Fatalf("rank/qualification missing from JSON: %+v %v", r, err)
	}
}
