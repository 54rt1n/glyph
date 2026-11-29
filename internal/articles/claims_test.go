package articles

import (
	"strings"
	"testing"
)

func TestLearningConservativePatterns(t *testing.T) {
	in := fixture("pressure.txt", `A relief valve is a type of pressure regulator.
Fittings such as angle joints and pipe couplers require regular cleaning.
A service tag means a durable marker for installed equipment.
A valve is not a type of wrench.
A valve could be a type of wrench.
"An elbow is a kind of capacitor."
Fittings such as caps, with bent surfaces, require checks.
The regulator is inexpensive.`)
	x := Extract(in)
	if len(x.Relations) != 4 {
		t.Fatalf("relations: %+v", x.Relations)
	}
	expected := [][3]string{
		{"relief valve", "is-a", "pressure regulator"},
		{"angle joints", "is-a", "Fittings"},
		{"pipe couplers", "is-a", "Fittings"},
		{"service tag", "definition", "durable marker for installed equipment"},
	}
	lines := strings.Split(in.Text, "\n")
	for i, row := range x.Relations {
		if want := expected[i]; want != [3]string{row.Subject.Text, row.Kind, row.Object.Text} {
			t.Fatalf("wanted %v got %+v", want, row)
		}
		line := lines[row.Evidence.LineStart-1]
		for _, s := range []Span{row.Subject, row.Object} {
			if s.Text != line[s.ByteStart-1:s.ByteEnd-1] {
				t.Fatalf("bad span: %+v", s)
			}
		}
		if e := row.Evidence; e.Excerpt != line[e.ByteStart-1:e.ByteEnd-1] {
			t.Fatalf("bad evidence: %+v", e)
		}
	}
}

func TestLearningScopesAliasAndSingleArticleTopics(t *testing.T) {
	first := fixture("acoustics.txt", `# Acoustic monitoring
Sound pressure level (SPL) measures acoustic noise.
A port carries acoustic energy.
The port tunes the loudspeaker.
Another port can resonate.
"noise monitor" is an alias for "sound recorder".`)
	second := fixture("operations.txt", `# Logistics
Service planning ledger (SPL) records deliveries.
A port serves a transport network.
The port accepts cargo.
A port can reject a shipment.
Negative pressure is not equivalent to positive pressure.`)
	solo := extractionIndex(t, []Input{first}, ModelProfile{}, Index{})
	one := solo.Report(1, "articles", "", 0, 8)
	if one.Articles.Items[0].Topics.Total == 0 || one.Articles.Items[0].SharedTopics.Total != 0 {
		t.Fatalf("unique article lost local topics %+v", one)
	}
	y := extractionIndex(t, []Input{first, second}, ModelProfile{}, Index{})
	q := y.Report(1, "show", "SPL", 0, 8)
	if q.Status != "ambiguous_alias" || q.Ambiguities.Total != 2 || q.Ambiguities.Items[0].ID == q.Ambiguities.Items[1].ID {
		t.Fatalf("unsafe alias lookup: %+v", q)
	}
	specific := y.Report(1, "show", q.Ambiguities.Items[0].ID, 0, 8)
	if specific.Status != "mention" || specific.Detail.Aliases.Total != 1 || specific.Detail.Aliases.Items[0].Evidence.Path != first.Path {
		t.Fatalf("cross-file alias consolidation: %+v", specific)
	}
	port := y.Report(1, "show", "port", 0, 8)
	if port.Status != "candidate" || port.Detail.Mentions.Total != 2 || port.Detail.Aliases.Total != 0 || port.Detail.Contexts == "" {
		t.Fatalf("surface aggregation conflated senses: %+v", port)
	}
	ref := y.Report(1, "show", "noise monitor", 0, 8)
	if ref.Status != "mention" || ref.Detail.Label != "sound recorder" || ref.Detail.Aliases.Items[0].Method != "explicit_alias" {
		t.Fatalf("missing explicit alias: %+v", ref)
	}
}
