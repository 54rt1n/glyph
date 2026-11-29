package articles

import (
	"strings"
	"testing"
)

func TestTermCorrectionCompoundsAndIndependence(t *testing.T) {
	input := fixture("operating.txt", `Tool allowlist narrows operations.
Tool allowlist follows policy.
Source provenance records origin.
Source provenance records revisions.
Text extraction gives a plain report.
Text extraction fails on drawings.
Evidence review records a dispute.
Evidence review separates assertions.
A branch boundary invalidates assumptions.
A branch boundary defines the scope.
Tool, text, source, and evidence recur.
Tool, text, source, and evidence recur twice.
Tool, text, source, and evidence recur again.
An edge router handles packets.
This edge router accepts updates.
An edge router rejects errors.
Router.
A flange is not a kind of sensor.
The flange fails.
Flange.`)
	x := Extract(input)
	got := map[string]Phrase{}
	for _, p := range x.Phrases {
		got[p.Key] = p
	}
	for _, term := range []string{"tool allowlist", "source provenance", "text extraction", "evidence review", "branch boundary", "flange", "router"} {
		if got[term].Key == "" {
			t.Errorf("term lost: %s", term)
		}
	}
	for _, term := range []string{"tool", "text", "source", "evidence", "branch"} {
		if got[term].Key != "" {
			t.Errorf("bare generic term survived: %s", term)
		}
	}
	// The router noun occurs as a literal subspan of nominated terms and
	// also independently. Nested-only spans incur the maximum penalty.
	r := got["router"].Rank
	if r.Nested < 2 || r.Independent == 0 || r.Penalty <= 0 || r.Penalty >= 6 ||
		got["router"].Score != r.Base-r.Penalty {
		t.Fatalf("undocumented rank: %+v", r)
	}
	if len(x.Relations) != 0 {
		t.Fatalf("negative mention converted into claim: %+v", x.Relations)
	}
}

func TestTermCorrectionSingleFileOrder(t *testing.T) {
	// An independent prose mention must stay eligible even with no compound.
	input := fixture("mechanisms.md", "## Quartz barrier\n\n## Agate partition\n\nBarrier.\nBarrier.\nBarrier.")
	x := extractionIndex(t, []Input{input}, ModelProfile{}, Index{})
	overview := x.Report(1, "overview", "", 0, 8)
	articles := x.Report(1, "articles", "", 0, 8)
	if len(overview.Candidates.Items) != len(articles.Articles.Items[0].Topics.Items) {
		t.Fatal("unexpected one-file budget")
	}
	for i, p := range overview.Candidates.Items {
		if label := articles.Articles.Items[0].Topics.Items[i].Label; label != p.Label {
			t.Fatalf("lone-file ordering at rank %d: %q vs %q", i, label, p.Label)
		}
	}
}

func TestTermCorrectionQualifiedTableAndExactLocators(t *testing.T) {
	input := fixture("qualification.md", strings.Join([]string{
		"# Stewards",
		"",
		"| Mechanism | Operational meaning | What it does not establish |",
		"| :--- | --- | ---: |",
		"| **Signal gate** | admits candidates with strong evidence | does not guarantee a match \x5c\x7c at every site |",
		"| wrong count | not a table row |",
		"| stale labels | never reuse these | ambiguous |",
		"",
		"| Measure | Operational definition |",
		"| --- | --- |",
		"| Timing bound | not a promise of completion |",
	}, "\n"))
	x := Extract(input)
	if len(x.Tables) != 2 || len(x.Tables[0].Columns) != 3 || len(x.Tables[1].Columns) != 2 || len(x.Relations) != 0 {
		t.Fatalf("invalid structural output: %+v %+v", x.Tables, x.Relations)
	}
	lines := strings.Split(input.Text, "\n")
	for _, row := range x.Tables {
		for _, col := range row.Columns {
			for _, e := range []Evidence{row.Evidence, col.Header, col.Cell} {
				if e.Excerpt != lines[e.LineStart-1][e.ByteStart-1:e.ByteEnd-1] {
					t.Fatalf("broken exact range: %+v", e)
				}
			}
		}
	}
	last := x.Tables[0].Columns[2]
	if last.Header.LineStart != 3 || last.Cell.LineStart != 5 ||
		strings.TrimSpace(last.Header.Excerpt) != "What it does not establish" ||
		!strings.Contains(last.Cell.Excerpt, "does not guarantee") {
		t.Fatalf("qualification lost: %+v", last)
	}
	index := extractionIndex(t, []Input{input}, ModelProfile{}, Index{})
	report := index.Report(1, "show", "signal gate", 0, 8)
	if report.Detail == nil || report.Detail.QualifiedRows.Total != 1 || report.Relations.Total != 0 {
		t.Fatalf("table treated as a relation or not navigable: %+v", report)
	}
}
