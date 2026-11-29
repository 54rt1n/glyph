package ontology

import (
	"cmp"
	"slices"
	"strings"
	"unicode"

	"github.com/rivo/uniseg"
)

type Page[T any] struct {
	Total int `json:"total"`
	Items []T `json:"items"`
}

func page[T any](all []T, offset, limit int) Page[T] {
	start := min(offset, len(all))
	items := all[start : start+min(limit, len(all)-start)]
	return Page[T]{Total: len(all), Items: append([]T{}, items...)}
}

type Coverage struct {
	Current     int `json:"current_sources"`
	Indexed     int `json:"current_processed"`
	Unprocessed int `json:"unprocessed"`
	Changed     int `json:"changed"`
	Deleted     int `json:"deleted"`
}

type ConceptPin struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Scope       string `json:"scope"`
	SourceCount int    `json:"source_count"`
	Origin      string `json:"origin,omitempty"`
}

type Ambiguity struct {
	Key      string           `json:"key"`
	Concepts Page[ConceptPin] `json:"concepts"`
}

type SourceLink struct {
	ID             string `json:"id"`
	Status         string `json:"status"`
	CurrentSummary string `json:"current_summary,omitempty"`
}

type RelationPin struct {
	From       string `json:"from"`
	Kind       string `json:"kind"`
	To         string `json:"to"`
	FromName   string `json:"from_name"`
	ToName     string `json:"to_name"`
	Provenance string `json:"provenance"`
	Origin     string `json:"origin,omitempty"`
}

func relationPin(r Relation, pins map[string]ConceptPin) RelationPin {
	return RelationPin{From: r.From, Kind: r.Kind, To: r.To, Provenance: r.Provenance, FromName: pins[r.From].Name, ToName: pins[r.To].Name}
}

type RelationView struct {
	RelationPin
	Other         ConceptPin       `json:"other"`
	Sources       Page[SourceLink] `json:"sources"`
	AuthoredLinks Page[string]     `json:"authored_links"`
}

type Detail struct {
	ID string `json:"id"`
	Terms
	Provenance       string              `json:"provenance"`
	Origin           string              `json:"origin,omitempty"`
	SourceExcerpt    string              `json:"source_excerpt,omitempty"`
	SourceProvenance string              `json:"source_provenance"`
	CorrectionReason string              `json:"correction_reason,omitempty"`
	AuthoredLinks    Page[string]        `json:"authored_links"`
	Sources          Page[SourceLink]    `json:"sources"`
	Relations        Page[RelationView]  `json:"relations"`
	Ambiguities      Page[Ambiguity]     `json:"ambiguities"`
	RejectedMerges   Page[RejectedMerge] `json:"rejected_merges"`
}

type Report struct {
	Version            int               `json:"version"`
	Revision           int64             `json:"revision"`
	Status             string            `json:"status"`
	Freshness          string            `json:"freshness"`
	Coverage           Coverage          `json:"coverage"`
	Relations          Page[RelationPin] `json:"relations"`
	RelationCount      int               `json:"relation_count"`
	CorrectionCount    int               `json:"correction_count"`
	RejectedMergeCount int               `json:"rejected_merge_count"`
	Offset             int               `json:"offset"`
	Limit              int               `json:"limit"`
	Concepts           Page[ConceptPin]  `json:"concepts"`
	Ambiguities        Page[Ambiguity]   `json:"ambiguities"`
	Query              string            `json:"query,omitempty"`
	NextOffset         *int              `json:"next_offset,omitempty"`
	CompilerVersion    int               `json:"compiler_version,omitempty"`
	ImportedRevision   int64             `json:"imported_revision,omitempty"`
	ImportedFreshness  string            `json:"imported_freshness,omitempty"`
	ImportedCoverage   *Coverage         `json:"imported_coverage,omitempty"`
	TagGroups          *Page[TagGroup]   `json:"tag_groups,omitempty"`
	Detail             *Detail           `json:"detail,omitempty"`
}

func BuildReport(p Proposal, rev int64, corpus string, total int, live map[string]string, term string, offset, limit int) Report {
	return buildReport(p, rev, corpus, total, live, term, offset, limit, nil, Proposal{})
}

func buildReport(p Proposal, rev int64, corpus string, total int, live map[string]string, term string, offset, limit int,
	layers *reportLayers, imported Proposal) (r Report) {
	r = Report{
		Version: Version, Revision: rev, Status: "overview", Freshness: "current",
		Offset: offset, Limit: limit, Concepts: page([]ConceptPin{}, 0, 0), Ambiguities: page([]Ambiguity{}, 0, 0),
		Relations: Page[RelationPin]{Total: len(p.Relations), Items: []RelationPin{}}, RelationCount: len(p.Relations), CorrectionCount: len(p.Corrections), RejectedMergeCount: len(p.RejectedMerges),
	}
	defer func() {
		var totals []int
		switch r.Status {
		case "overview", "empty":
			totals = []int{r.Concepts.Total, r.Relations.Total, r.Ambiguities.Total}
			if r.TagGroups != nil {
				totals = append(totals, r.TagGroups.Total)
			}
		case "ambiguous":
			totals = []int{r.Concepts.Total}
		case "concept":
			d := r.Detail
			totals = []int{d.Sources.Total, d.Relations.Total, d.Ambiguities.Total, d.RejectedMerges.Total, d.AuthoredLinks.Total}
		}
		for _, total := range totals {
			if total > offset && total-offset > limit {
				next := offset + limit
				r.NextOffset = &next
				return
			}
		}
	}()
	var statuses map[string]string
	r.Coverage, statuses = sourceCoverage(p.Sources, total, live)
	importedStatuses := statuses
	if layers != nil {
		r.CompilerVersion, r.ImportedRevision = layers.compilerVersion, layers.importedRevision
		if layers.importedRevision > 0 {
			c, ss := sourceCoverage(imported.Sources, total, live)
			r.ImportedCoverage, importedStatuses = &c, ss
			r.ImportedFreshness = "current"
			if imported.Corpus != corpus {
				r.ImportedFreshness = "stale"
			}
		}
	}
	conceptOrigin := func(id string) string {
		if layers == nil {
			return ""
		}
		if layers.concepts[id] {
			return LocalAuthoredConcept
		}
		return ImportedSemantic
	}
	relPin := func(rel Relation, pins map[string]ConceptPin) RelationPin {
		pin := relationPin(rel, pins)
		if layers != nil {
			pin.Origin = ImportedSemantic
			if layers.relations[relationKey(rel)] {
				pin.Origin = LocalAuthoredLink
			}
		}
		return pin
	}
	if rev == 0 {
		r.Status, r.Freshness = "not_generated", "not_generated"
		return r
	}
	if corpus != p.Corpus {
		r.Freshness = "stale"
	}

	pins := []ConceptPin{}
	byID := map[string]Concept{}
	pinByID := map[string]ConceptPin{}
	nameKey := map[string]string{}
	corrections := map[string]Correction{}
	keys := map[string][]ConceptPin{}
	for _, c := range p.Corrections {
		corrections[c.ID] = c
	}
	for _, c := range p.Concepts {
		if fix, ok := corrections[c.ID]; ok {
			c.Terms = fix.Terms
		}
		pin := ConceptPin{ID: c.ID, Name: c.Name, Scope: c.Scope, SourceCount: len(c.Sources), Origin: conceptOrigin(c.ID)}
		pins = append(pins, pin)
		byID[c.ID], pinByID[c.ID] = c, pin
		nameKey[c.ID] = Key(c.Name)
	}
	slices.SortFunc(pins, func(a, b ConceptPin) int {
		return cmp.Or(strings.Compare(nameKey[a.ID], nameKey[b.ID]), strings.Compare(a.ID, b.ID))
	})
	for _, pin := range pins {
		c := byID[pin.ID]
		for _, label := range append([]string{c.Name}, c.Aliases...) {
			k := Key(label)
			keys[k] = append(keys[k], pin)
		}
	}

	ambiguous := map[string]bool{}
	for k, ps := range keys {
		if len(ps) > 1 {
			ambiguous[k] = true
		}
	}
	relations := slices.Clone(p.Relations)
	slices.SortFunc(relations, func(a, b Relation) int {
		return cmp.Or(strings.Compare(nameKey[a.From], nameKey[b.From]),
			strings.Compare(a.Kind, b.Kind), strings.Compare(nameKey[a.To], nameKey[b.To]),
			strings.Compare(a.From, b.From), strings.Compare(a.To, b.To))
	})
	if term == "" {
		if len(p.Concepts) == 0 {
			r.Status = "empty"
		}
		r.Concepts = page(pins, offset, limit)
		if layers != nil {
			groups := page(layers.tagGroups, offset, limit)
			r.TagGroups = &groups
		}
		for _, rel := range page(relations, offset, limit).Items {
			r.Relations.Items = append(r.Relations.Items, relPin(rel, pinByID))
		}
		r.Ambiguities = ambiguityPage(ambiguous, keys, offset, limit)
		return r
	}

	c, ok := byID[term]
	if !ok {
		k := Key(term)
		switch len(keys[k]) {
		case 0:
			r.Status = "not_found"
			return r
		case 1:
			c = byID[keys[k][0].ID]
		default:
			r.Status, r.Query = "ambiguous", term
			r.Concepts = page(keys[k], offset, limit)
			return r
		}
	}

	r.Status = "concept"
	origin := conceptOrigin(c.ID)
	d := Detail{ID: c.ID, Terms: c.Terms, Provenance: c.Provenance, SourceProvenance: c.Provenance, Origin: origin,
		Sources: sourcePage(c.Sources, importedStatuses, offset, limit), AuthoredLinks: page(c.AuthoredLinks, offset, limit)}
	if origin == LocalAuthoredConcept {
		d.SourceExcerpt, d.Definition = d.Definition, ""
		d.Sources = sourcePage(c.Sources, statuses, offset, limit)
	}
	if fix, ok := corrections[c.ID]; ok {
		d.Provenance, d.CorrectionReason = "reviewed", fix.Reason
	}
	conceptKeys := map[string]bool{}
	for _, label := range append([]string{c.Name}, c.Aliases...) {
		if k := Key(label); ambiguous[k] {
			conceptKeys[k] = true
		}
	}
	d.Ambiguities = ambiguityPage(conceptKeys, keys, offset, limit)
	var rs []Relation
	for _, rel := range relations {
		if rel.From == c.ID || rel.To == c.ID {
			rs = append(rs, rel)
		}
	}
	rp := page(rs, offset, limit)
	d.Relations = Page[RelationView]{Total: rp.Total, Items: []RelationView{}}
	for _, rel := range rp.Items {
		other := rel.To
		if other == c.ID {
			other = rel.From
		}
		pin, ss := relPin(rel, pinByID), importedStatuses
		if pin.Origin == LocalAuthoredLink {
			ss = statuses
		}
		d.Relations.Items = append(d.Relations.Items, RelationView{
			RelationPin: pin, Other: pinByID[other],
			Sources: sourcePage(rel.Sources, ss, 0, limit), AuthoredLinks: page(rel.AuthoredLinks, 0, limit),
		})
	}
	var rejections []RejectedMerge
	for _, m := range p.RejectedMerges {
		if m.A == c.ID || m.B == c.ID {
			rejections = append(rejections, m)
		}
	}
	d.RejectedMerges = page(rejections, offset, limit)
	r.Detail = &d
	return r
}

func sourceCoverage(stamps []SourceStamp, total int, live map[string]string) (c Coverage, statuses map[string]string) {
	c.Current = total
	statuses = map[string]string{}
	for _, s := range stamps {
		actual, ok := live[s.ID]
		switch {
		case !ok:
			statuses[s.ID] = "deleted"
			c.Deleted++
		case actual != s.Fingerprint:
			statuses[s.ID] = "changed"
			c.Changed++
		default:
			statuses[s.ID] = "current"
			c.Indexed++
		}
	}
	c.Unprocessed = total - c.Indexed - c.Changed
	return c, statuses
}

func ambiguityPage(selected map[string]bool, keys map[string][]ConceptPin, offset, limit int) Page[Ambiguity] {
	ks := make([]string, 0, len(selected))
	for k := range selected {
		ks = append(ks, k)
	}
	slices.Sort(ks)
	kp := page(ks, offset, limit)
	all := []Ambiguity{}
	for _, k := range kp.Items {
		all = append(all, Ambiguity{Key: k, Concepts: page(keys[k], 0, limit)})
	}
	return Page[Ambiguity]{Total: kp.Total, Items: all}
}

func sourcePage(ids []string, statuses map[string]string, offset, limit int) Page[SourceLink] {
	ip := page(ids, offset, limit)
	out := Page[SourceLink]{Total: ip.Total, Items: []SourceLink{}}
	for _, id := range ip.Items {
		out.Items = append(out.Items, SourceLink{ID: id, Status: statuses[id]})
	}
	return out
}

// SafeText is deliberately presentation-only. Retain Unicode, but remove
// terminal controls, bidi overrides and embedded line separators.
func SafeText(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.In(r, unicode.Zl, unicode.Zp) || unicode.IsSpace(r):
			return ' '
		case unsafeFormat(r):
			return -1
		default:
			return r
		}
	}, s)
}

// Width measures terminal cells, unlike UTF-8 bytes or rune counts.
func Width(s string) int { return uniseg.StringWidth(s) }

func Clip(s string, width int) string {
	s = SafeText(s)
	if Width(s) <= width {
		return s
	}
	if width < 3 {
		return strings.Repeat(".", max(0, width))
	}
	head, _ := splitWidth(s, width-3)
	return head + "..."
}

func splitWidth(s string, width int) (string, string) {
	g := uniseg.NewGraphemes(s)
	cells, end := 0, 0
	for g.Next() {
		if cells+g.Width() > width {
			break
		}
		cells += g.Width()
		_, end = g.Positions()
	}
	return s[:end], s[end:]
}

func Wrap(s string, width int) []string {
	var lines []string
	line, cells := "", 0
	for _, word := range strings.Fields(SafeText(s)) {
		w := Width(word)
		if line != "" && cells+1+w > width {
			lines = append(lines, line)
			line, cells = "", 0
		}
		for w > width {
			head, rest := splitWidth(word, width)
			if head == "" {
				break
			}
			lines = append(lines, head)
			word, w = rest, Width(rest)
		}
		if line != "" {
			line += " "
			cells++
		}
		line += word
		cells += w
	}
	if line != "" {
		lines = append(lines, line)
	}
	return lines
}
