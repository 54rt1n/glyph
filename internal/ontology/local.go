package ontology

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// LocalCompilerVersion invalidates cached output independently of the
// public import contract. Bump it when changing extraction or link rules.
const LocalCompilerVersion = 1

type LocalSource struct {
	SourceStamp
	Summary string          `json:"summary,omitempty"`
	Body    *string         `json:"body,omitempty"`
	Type    string          `json:"type,omitempty"`
	Meta    string          `json:"meta,omitempty"`
	Tags    json.RawMessage `json:"tags"`
	Refs    json.RawMessage `json:"refs"`
	Links   json.RawMessage `json:"links"`
}

type TagGroup struct {
	Tag         string `json:"tag"`
	SourceCount int    `json:"source_count"`
}

type LocalIndex struct {
	Corpus    string        `json:"corpus"`
	Sources   []SourceStamp `json:"sources"`
	Concepts  []Concept     `json:"concepts"`
	Relations []Relation    `json:"relations"`
	TagGroups []TagGroup    `json:"tag_groups"`
}

type authoredLink struct {
	ID   string `json:"id"`
	From string `json:"from"`
	To   string `json:"to"`
	Kind string `json:"kind"`
}

// CompileLocal extracts one explicitly authored concept at most per glyph.
// The second pass resolves explicit links only when both endpoint glyphs
// supplied concepts. It neither clusters by spelling nor lifts tag membership
// into semantic edges. Output relations retain the original authored labels.
func CompileLocal(ctx context.Context, corpus string, sources []LocalSource) (LocalIndex, error) {
	out := LocalIndex{
		Corpus: corpus, Sources: []SourceStamp{}, Concepts: []Concept{},
		Relations: []Relation{}, TagGroups: []TagGroup{},
	}
	byGlyph := map[string]string{}
	tags := map[string]int{}
	for _, src := range sources {
		if err := ctx.Err(); err != nil {
			return LocalIndex{}, err
		}
		out.Sources = append(out.Sources, src.SourceStamp)
		var labels []string
		if err := json.Unmarshal(src.Tags, &labels); err != nil {
			return LocalIndex{}, fmt.Errorf("read tags for %s: %w", src.ID, err)
		}
		for _, tag := range labels {
			tags[tag]++
		}
		terms, ok := extractLocalTerms(src)
		if !ok {
			continue
		}
		id := "c-local-" + src.ID
		if !validID(id) {
			sum := sha256.Sum256([]byte(src.ID))
			id = fmt.Sprintf("c-local-x-%x", sum[:24])
		}
		byGlyph[src.ID] = id
		out.Concepts = append(out.Concepts, Concept{
			ID: id, Terms: terms, Evidence: Evidence{Provenance: "asserted", Sources: []string{src.ID}},
		})
	}
	for _, src := range sources {
		if err := ctx.Err(); err != nil {
			return LocalIndex{}, err
		}
		if byGlyph[src.ID] == "" {
			continue
		}
		var links []authoredLink
		if err := json.Unmarshal(src.Links, &links); err != nil {
			return LocalIndex{}, fmt.Errorf("read links for %s: %w", src.ID, err)
		}
		for _, link := range links {
			// Incident links are listed at both ends; process only the authored
			// direction's starting glyph. Self links do not connect concepts.
			if link.From != src.ID || link.To == src.ID || byGlyph[link.To] == "" {
				continue
			}
			out.Relations = append(out.Relations, Relation{
				From: byGlyph[link.From], Kind: link.Kind, To: byGlyph[link.To],
				Evidence: Evidence{Provenance: "asserted", Sources: []string{link.From, link.To}, AuthoredLinks: []string{link.ID}},
			})
		}
	}
	for tag, n := range tags {
		out.TagGroups = append(out.TagGroups, TagGroup{Tag: tag, SourceCount: n})
	}
	sortBy(out.TagGroups, func(group TagGroup) string { return group.Tag })
	return out, nil
}

func extractLocalTerms(src LocalSource) (Terms, bool) {
	body := ""
	if src.Body != nil {
		body = strings.TrimSpace(*src.Body)
	}
	first, rest, _ := strings.Cut(body, "\n")
	heading := strings.TrimSpace(first)
	name := strings.TrimSpace(src.Summary)
	scope := "Authored concept glyph"
	if Key(src.Type) != "concept" {
		scope = "Explicit source declaration"
	}
	// A leading declaration is explicit, including in an ordinary note.
	// Mid-body references, Markdown headings without this declaration, tags,
	// and words merely repeated in multiple glyphs are not declarations.
	switch {
	case strings.HasPrefix(heading, "# Concept: "):
		name, body = strings.TrimSpace(strings.TrimPrefix(heading, "# Concept: ")), strings.TrimSpace(rest)
	case strings.HasPrefix(heading, "Concept: "):
		name, body = strings.TrimSpace(strings.TrimPrefix(heading, "Concept: ")), strings.TrimSpace(rest)
	case Key(src.Type) != "concept":
		return Terms{}, false
	case name == "" && strings.HasPrefix(heading, "# "):
		name, body = strings.TrimSpace(strings.TrimPrefix(heading, "# ")), strings.TrimSpace(rest)
	}
	if name == "" {
		return Terms{}, false
	}
	return Terms{Name: name, Scope: scope, Definition: sourceExcerpt(body), Aliases: []string{}}, true
}

func sourceExcerpt(body string) string {
	var parts []string
	for line := range strings.SplitSeq(body, "\n") {
		if line = strings.TrimSpace(line); line == "" {
			break
		}
		parts = append(parts, line)
	}
	text := strings.Join(parts, " ")
	const maxRunes = 400
	if runes := []rune(text); len(runes) > maxRunes {
		text = string(runes[:maxRunes-3]) + "..."
	}
	return text
}

const (
	LocalAuthoredConcept = "local_authored_concept"
	LocalAuthoredLink    = "local_authored_link"
	ImportedSemantic     = "imported"
)

type reportLayers struct {
	importedRevision int64
	concepts         map[string]bool
	relations        map[string]bool
	tagGroups        []TagGroup
	compilerVersion  int
}

// BuildLocalReport composes the two layers for display only. Imported IDs and
// their mapped glyphs take precedence; unknown equivalence is not a merge.
// A changed or deleted source does not demote or remove imported material.
func BuildLocalReport(local LocalIndex, rev int64, compiler int, imported Proposal, importedRev int64,
	term string, offset, limit int) Report {
	live := make(map[string]string, len(local.Sources))
	for _, s := range local.Sources {
		live[s.ID] = s.Fingerprint
	}
	p := Empty(local.Corpus)
	p.Sources = local.Sources
	layers := reportLayers{
		importedRevision: importedRev, concepts: map[string]bool{}, relations: map[string]bool{},
		tagGroups: local.TagGroups, compilerVersion: compiler,
	}
	claimedGlyphs := map[string]bool{}
	reserved := map[string]bool{}
	if importedRev > 0 {
		p.Concepts, p.Relations = slices.Clone(imported.Concepts), slices.Clone(imported.Relations)
		p.Corrections, p.RejectedMerges = imported.Corrections, imported.RejectedMerges
		for _, c := range imported.Concepts {
			reserved[c.ID] = true
			for _, id := range c.Sources {
				claimedGlyphs[id] = true
			}
		}
		for _, c := range imported.Corrections {
			reserved[c.ID] = true
		}
		for _, m := range imported.RejectedMerges {
			reserved[m.A], reserved[m.B] = true, true
		}
	}
	for _, c := range local.Concepts {
		if !reserved[c.ID] && !claimedGlyphs[c.Sources[0]] {
			layers.concepts[c.ID] = true
			p.Concepts = append(p.Concepts, c)
		}
	}
	for _, rel := range local.Relations {
		if layers.concepts[rel.From] && layers.concepts[rel.To] {
			layers.relations[relationKey(rel)] = true
			p.Relations = append(p.Relations, rel)
		}
	}
	return buildReport(p, rev, local.Corpus, len(live), live, term, offset, limit, &layers, imported)
}
