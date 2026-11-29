// Package ontology defines the local, versioned handoff from semantic
// extraction/reconciliation to deterministic validation and reporting.
package ontology

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	Version    = 1
	MaxPayload = 16 << 20
)

type SourceStamp struct {
	ID          string `json:"id"`
	Fingerprint string `json:"fingerprint"`
}

type Terms struct {
	Name       string   `json:"name"`
	Scope      string   `json:"scope"`
	Definition string   `json:"definition"`
	Aliases    []string `json:"aliases"`
}

type Evidence struct {
	Provenance    string   `json:"provenance"`
	Sources       []string `json:"sources"`
	AuthoredLinks []string `json:"authored_links,omitempty"`
}

type Concept struct {
	ID string `json:"id"`
	Terms
	Evidence
}

type Relation struct {
	From string `json:"from"`
	Kind string `json:"kind"`
	To   string `json:"to"`
	Evidence
}

// Corrections fix the published wording, not the source evidence. Refreshes
// must still supply current evidence before a corrected concept can be shown.
type Correction struct {
	ID string `json:"id"`
	Terms
	Reason string `json:"reason"`
}

type RejectedMerge struct {
	A      string `json:"a"`
	B      string `json:"b"`
	Reason string `json:"reason"`
}

type Proposal struct {
	Version        int             `json:"version"`
	BaseRevision   *int64          `json:"base_revision"`
	Corpus         string          `json:"corpus"`
	Sources        []SourceStamp   `json:"sources"`
	Concepts       []Concept       `json:"concepts"`
	Relations      []Relation      `json:"relations"`
	Corrections    []Correction    `json:"corrections"`
	RejectedMerges []RejectedMerge `json:"rejected_merges"`
}

func Empty(corpus string) Proposal {
	return Proposal{
		Version: Version, BaseRevision: new(int64), Corpus: corpus,
		Sources: []SourceStamp{}, Concepts: []Concept{}, Relations: []Relation{},
		Corrections: []Correction{}, RejectedMerges: []RejectedMerge{},
	}
}

// Decode rejects unknown fields, duplicate keys (including case variants), null
// values, trailing data and excessive nesting before validation of the graph.
func Decode(r io.Reader) (Proposal, error) {
	var p Proposal
	data, err := io.ReadAll(io.LimitReader(r, MaxPayload+1))
	if err != nil {
		return p, err
	}
	if len(data) > MaxPayload {
		return p, fmt.Errorf("ontology proposal exceeds %d bytes", MaxPayload)
	}
	if !utf8.Valid(data) {
		return p, fmt.Errorf("ontology proposal is not UTF-8")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if err := value(d, 0); err != nil {
		return p, err
	}
	if _, err := d.Token(); err != io.EOF {
		return p, fmt.Errorf("unexpected data after ontology proposal")
	}
	d = json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&p); err != nil {
		return p, err
	}
	return p, p.normalize()
}

func value(d *json.Decoder, depth int) error {
	if depth > 16 {
		return fmt.Errorf("ontology proposal nested too deeply")
	}
	t, err := d.Token()
	if err != nil {
		return err
	}
	switch t {
	case nil:
		return fmt.Errorf("null is not allowed in an ontology proposal")
	case json.Delim('{'):
		seen := map[string]bool{}
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return err
			}
			k := key.(string)
			if strings.IndexFunc(k, func(r rune) bool { return r != '_' && (r < 'a' || r > 'z') }) != -1 {
				return fmt.Errorf("ontology field names must be lowercase: %q", k)
			}
			if seen[k] {
				return fmt.Errorf("duplicate field %q", k)
			}
			seen[k] = true
			if err := value(d, depth+1); err != nil {
				return err
			}
		}
	case json.Delim('['):
		for d.More() {
			if err := value(d, depth+1); err != nil {
				return err
			}
		}
	default:
		return nil
	}
	_, err = d.Token()
	return err
}

var (
	conceptID   = regexp.MustCompile(`^c-[a-z0-9]+(-[a-z0-9]+)*$`)
	fingerprint = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

func validID(id string) bool { return len(id) <= 64 && conceptID.MatchString(id) }

// Key is deliberately exact apart from whitespace and Unicode simple lowercase.
// Sharing a key is ambiguity, not evidence of identity.
func Key(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

// Allow join controls used by some scripts and emoji; strip terminal and
// other formatting controls, including bidi overrides, in rendered text.
func unsafeFormat(r rune) bool {
	return unicode.IsControl(r) || (unicode.In(r, unicode.Cf) && r != '\u200c' && r != '\u200d')
}

func line(s string, max int) bool {
	return s != "" && len(s) <= max && strings.TrimSpace(s) == s &&
		strings.IndexFunc(s, func(r rune) bool { return unsafeFormat(r) || unicode.In(r, unicode.Zl, unicode.Zp) }) == -1
}

func (t *Terms) normalize() error {
	if !line(t.Name, 120) || !line(t.Scope, 240) || !line(t.Definition, 600) || t.Aliases == nil || len(t.Aliases) > 20 {
		return fmt.Errorf("name, scope, and definition must be nonempty bounded single lines; aliases must be an array of up to 20 names")
	}
	seen := map[string]bool{Key(t.Name): true}
	for _, a := range t.Aliases {
		if !line(a, 120) || seen[Key(a)] {
			return fmt.Errorf("invalid or duplicate alias %q", a)
		}
		seen[Key(a)] = true
	}
	sortBy(t.Aliases, Key)
	return nil
}

func (e *Evidence) normalize(sources map[string]bool) error {
	if e.Provenance != "asserted" && e.Provenance != "inferred" {
		return fmt.Errorf("provenance must be asserted or inferred; reviewed wording requires a correction")
	}
	if len(e.Sources) == 0 {
		return fmt.Errorf("missing source evidence")
	}
	slices.Sort(e.Sources)
	for i, id := range e.Sources {
		if !sources[id] {
			return fmt.Errorf("unknown or unlisted source %q", id)
		}
		if i > 0 && id == e.Sources[i-1] {
			return fmt.Errorf("duplicate source %q", id)
		}
	}
	slices.Sort(e.AuthoredLinks)
	for i, id := range e.AuthoredLinks {
		if !line(id, 128) || (i > 0 && id == e.AuthoredLinks[i-1]) {
			return fmt.Errorf("invalid or duplicate authored link %q", id)
		}
	}
	return nil
}

// CheckAuthoredLinks requires both linked glyphs to have been cited. A
// structural link is supporting context, not proof of a concept-level edge.
func (e Evidence) CheckAuthoredLinks(links map[string][2]string) error {
	for _, id := range e.AuthoredLinks {
		ends, ok := links[id]
		if !ok {
			return fmt.Errorf("unknown authored link %q", id)
		}
		if _, ok := slices.BinarySearch(e.Sources, ends[0]); !ok {
			return fmt.Errorf("authored link %q requires both endpoint glyphs in sources", id)
		}
		if _, ok := slices.BinarySearch(e.Sources, ends[1]); !ok {
			return fmt.Errorf("authored link %q requires both endpoint glyphs in sources", id)
		}
	}
	return nil
}

func sortBy[T any](ts []T, key func(T) string) {
	slices.SortFunc(ts, func(a, b T) int { return strings.Compare(key(a), key(b)) })
}

func relationKey(r Relation) string   { return r.From + "\x00" + r.Kind + "\x00" + r.To }
func mergeKey(m RejectedMerge) string { return m.A + "\x00" + m.B }

func (p *Proposal) normalize() error {
	if p.Version != Version {
		return fmt.Errorf("unsupported ontology contract version %d (want %d)", p.Version, Version)
	}
	if p.BaseRevision == nil || *p.BaseRevision < 0 || !fingerprint.MatchString(p.Corpus) {
		return fmt.Errorf("nonnegative base_revision and a corpus fingerprint are required")
	}
	if p.Sources == nil || p.Concepts == nil || p.Relations == nil || p.Corrections == nil || p.RejectedMerges == nil {
		return fmt.Errorf("sources, concepts, relations, corrections and rejected_merges arrays are required")
	}
	sources := map[string]bool{}
	for _, s := range p.Sources {
		if !line(s.ID, 128) || !fingerprint.MatchString(s.Fingerprint) || sources[s.ID] {
			return fmt.Errorf("invalid or duplicate source stamp %q", s.ID)
		}
		sources[s.ID] = true
	}
	concepts := map[string]bool{}
	for i := range p.Concepts {
		c := &p.Concepts[i]
		if !validID(c.ID) || concepts[c.ID] {
			return fmt.Errorf("invalid or duplicate concept id %q", c.ID)
		}
		concepts[c.ID] = true
		if err := c.Terms.normalize(); err != nil {
			return fmt.Errorf("concept %s: %w", c.ID, err)
		}
		if err := c.Evidence.normalize(sources); err != nil {
			return fmt.Errorf("concept %s: %w", c.ID, err)
		}
	}
	relations := map[string]bool{}
	for i := range p.Relations {
		r := &p.Relations[i]
		key := relationKey(*r)
		if r.From == r.To || !concepts[r.From] || !concepts[r.To] || relations[key] {
			return fmt.Errorf("relation %s %s %s: self edge, duplicate or unknown endpoint", r.From, r.Kind, r.To)
		}
		relations[key] = true
		switch r.Kind {
		case "is-a", "part-of", "depends-on", "contrasts-with", "related-to":
		default:
			return fmt.Errorf("unknown relation kind %q", r.Kind)
		}
		if err := r.Evidence.normalize(sources); err != nil {
			return fmt.Errorf("relation %s %s %s: %w", r.From, r.Kind, r.To, err)
		}
	}
	for _, kind := range []string{"is-a", "part-of"} {
		if cyclic(p.Relations, kind) {
			return fmt.Errorf("%s hierarchy contains a cycle", kind)
		}
	}
	corrections := map[string]bool{}
	for i := range p.Corrections {
		c := &p.Corrections[i]
		if !validID(c.ID) || corrections[c.ID] || !line(c.Reason, 600) {
			return fmt.Errorf("invalid or duplicate correction for %q", c.ID)
		}
		corrections[c.ID] = true
		if err := c.Terms.normalize(); err != nil {
			return fmt.Errorf("correction %s: %w", c.ID, err)
		}
	}
	rejections := map[string]bool{}
	for i := range p.RejectedMerges {
		m := &p.RejectedMerges[i]
		if m.A > m.B {
			m.A, m.B = m.B, m.A
		}
		key := mergeKey(*m)
		if !validID(m.A) || !validID(m.B) || m.A == m.B || !line(m.Reason, 600) || rejections[key] {
			return fmt.Errorf("invalid or duplicate rejected merge %q / %q", m.A, m.B)
		}
		rejections[key] = true
	}
	sortBy(p.Sources, func(x SourceStamp) string { return x.ID })
	sortBy(p.Concepts, func(x Concept) string { return x.ID })
	sortBy(p.Relations, relationKey)
	sortBy(p.Corrections, func(x Correction) string { return x.ID })
	sortBy(p.RejectedMerges, mergeKey)
	return nil
}

// Kahn's algorithm avoids recursion on a large valid hierarchy.
func cyclic(rs []Relation, kind string) bool {
	edges := map[string][]string{}
	degrees := map[string]int{}
	for _, r := range rs {
		if r.Kind == kind {
			edges[r.From] = append(edges[r.From], r.To)
			degrees[r.From] += 0
			degrees[r.To]++
		}
	}
	queue := []string{}
	for id, n := range degrees {
		if n == 0 {
			queue = append(queue, id)
		}
	}
	for i := 0; i < len(queue); i++ {
		for _, to := range edges[queue[i]] {
			degrees[to]--
			if degrees[to] == 0 {
				queue = append(queue, to)
			}
		}
	}
	return len(queue) != len(degrees)
}
