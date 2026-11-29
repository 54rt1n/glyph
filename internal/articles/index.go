package articles

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/54rt1n/glyph/internal/embed"
)

const (
	MaxCandidates = 128
	MaxTopics     = 24
	MaxNeighbors  = 6
	maxDims       = 2048
)

type Candidate struct {
	ID       string       `json:"id"`
	Key      string       `json:"key"`
	Label    string       `json:"label"`
	Score    int          `json:"score"`
	Evidence []Evidence   `json:"evidence"`
	Ranks    []SourceRank `json:"ranks"`
}

type SourceRank struct {
	Path string `json:"path"`
	TermRank
}

type Topic struct {
	ID          string     `json:"id"`
	Label       string     `json:"label"`
	CandidateID string     `json:"candidate_id"`
	Evidence    []Evidence `json:"evidence"`
}

type Article struct {
	Source
	Title       string   `json:"title,omitempty"`
	Topics      []string `json:"topic_ids"`
	PhraseCount int      `json:"phrase_count"`
	Salient     []Phrase `json:"salient,omitempty"`
}

type Similarity struct {
	ID    string  `json:"id"`
	Label string  `json:"label"`
	Kind  string  `json:"kind"`
	Score float64 `json:"score"`
}

type Vectors struct {
	Key    string               `json:"key"`
	Model  string               `json:"model"`
	Dims   int                  `json:"dims"`
	Values map[string][]float32 `json:"values"`
}

type ModelProfile struct {
	Key   string
	Model string
	Load  func() (embed.Embedder, error)
}

type Index struct {
	Articles       []Article               `json:"articles"`
	Candidates     []Candidate             `json:"candidates"`
	Topics         []Topic                 `json:"topics"`
	Neighbors      map[string][]Similarity `json:"neighbors"`
	SimilarityMode string                  `json:"similarity_mode"`
	Aliases        []Alias                 `json:"aliases,omitempty"`
	Tables         []QualifiedRow          `json:"qualified_tables,omitempty"`
	Relations      []Relation              `json:"relations,omitempty"`
	Vectors        *Vectors                `json:"vectors,omitempty"`
}

// Manifest hashes ordered registry paths, source content/read status,
// compiler versions, and the local model profile. No metadata hit can
// suppress an article content hash.
func Manifest(inputs []Input, modelKey string) string {
	stamps := make([]Source, 0, len(inputs))
	for _, in := range inputs {
		stamps = append(stamps, in.Source)
	}
	blob, _ := json.Marshal(stamps) // Source contains strings and bounded integers.
	h := sha256.New()
	fmt.Fprintf(h, "%d/%d/%q/", ExtractionVersion, ReconciliationVersion, modelKey)
	h.Write(blob)
	return fmt.Sprintf("%x", h.Sum(nil))
}

func idFor(prefix, key string) string {
	digest := sha256.Sum256([]byte(key))
	return fmt.Sprintf("%s-%x", prefix, digest[:10])
}

// Reconcile groups equal normalized strings while keeping their separate
// contexts. A topic is exact shared phrase evidence in at least two files;
// vector and lexical similarities are display-only neighbor suggestions.
func Reconcile(ctx context.Context, inputs []Input, extracts map[string]Extraction, profile ModelProfile, previous Index) (Index, error) {
	out := Index{Articles: []Article{}, Candidates: []Candidate{}, Topics: []Topic{}, Neighbors: map[string][]Similarity{}, SimilarityMode: "lexical"}
	byKey := map[string]Candidate{}
	displayScores := map[string]int{}
	strongCounts := map[string]int{}
	seen := map[string]map[string]bool{}
	for _, input := range inputs {
		x, ok := extracts[input.Path]
		a := Article{Source: input.Source, Topics: []string{}}
		if ok {
			a.Title, a.PhraseCount = x.Title, len(x.Phrases)
			a.Salient = x.Phrases[:min(12, len(x.Phrases))]
			out.Relations = appendClaims(out.Relations, x.Relations, 64)
			out.Aliases = appendClaims(out.Aliases, x.Aliases, 128)
			out.Tables = append(out.Tables, x.Tables...)
			for _, p := range x.Phrases {
				c := byKey[p.Key]
				if c.ID == "" {
					c.ID, c.Key = idFor("a", p.Key), p.Key
				}
				if c.Label == "" || p.Score > displayScores[p.Key] {
					c.Label = p.Label
					displayScores[p.Key] = p.Score
				}
				c.Score += p.Score
				c.Ranks = append(c.Ranks, SourceRank{Path: input.Path, TermRank: p.Rank})
				strongCounts[p.Key]++
				if seen[p.Key] == nil {
					seen[p.Key] = map[string]bool{}
				}
				seen[p.Key][p.Evidence.Path] = true
				c.Evidence = append(c.Evidence, p.Evidence)
				byKey[p.Key] = c
			}
		}
		out.Articles = append(out.Articles, a)
	}
	// A strong local seed can be corroborated by a one-off exact phrase
	// in other files. Those extra contexts affect support, not local salience.
	for _, in := range inputs {
		for _, m := range extracts[in.Path].Matches {
			c, ok := byKey[m.Key]
			if !ok || seen[m.Key][in.Path] {
				continue
			}
			seen[m.Key][in.Path] = true
			c.Evidence = append(c.Evidence, m.Evidence)
			byKey[m.Key] = c
		}
	}
	all := make([]Candidate, 0, len(byKey))
	for _, c := range byKey {
		n := len(c.Evidence)
		// Strong within-file salience, with modest shared support; prefer
		// specific phrases over terms present in almost every file.
		c.Score = c.Score/strongCounts[c.Key]*10 + min(n, 4)*15
		slices.SortFunc(c.Evidence, func(a, b Evidence) int { return strings.Compare(a.Path, b.Path) })
		if len(extracts) >= 4 && n*4 > len(extracts)*3 {
			c.Score -= 12
		}
		all = append(all, c)
	}
	slices.SortFunc(all, func(a, b Candidate) int {
		if len(extracts) == 1 && a.Score == b.Score && a.Evidence[0].LineStart != b.Evidence[0].LineStart {
			return a.Evidence[0].LineStart - b.Evidence[0].LineStart
		}
		return compareCandidate(a, b)
	})
	out.Candidates = append(out.Candidates, all[:min(len(all), MaxCandidates)]...)

	// Topic rows use visible candidates only. Suppress redundant containment
	// variants with identical memberships, not distinct meanings.
	var shared []Candidate
	for _, c := range out.Candidates {
		if len(c.Evidence) >= 2 && (strings.Contains(c.Key, " ") || hasExplicitTermEvidence(c.Evidence)) {
			shared = append(shared, c)
		}
	}
	slices.SortFunc(shared, func(a, b Candidate) int {
		if len(a.Evidence) != len(b.Evidence) {
			return len(b.Evidence) - len(a.Evidence)
		}
		return compareCandidate(a, b)
	})
	topicByPath := map[string][]string{}
	var selected []Candidate
	for _, c := range shared {
		redundant := false
		for _, p := range selected {
			if samePaths(p.Evidence, c.Evidence) && (containsPhrase(c.Key, p.Key) || containsPhrase(p.Key, c.Key)) {
				redundant = true
				break
			}
		}
		if redundant {
			continue
		}
		selected = append(selected, c)
		t := Topic{ID: idFor("t", c.Key), Label: c.Label, CandidateID: c.ID, Evidence: c.Evidence}
		out.Topics = append(out.Topics, t)
		for _, ev := range c.Evidence {
			topicByPath[ev.Path] = append(topicByPath[ev.Path], t.ID)
		}
		if len(selected) == MaxTopics {
			break
		}
	}
	for i := range out.Articles {
		if ids := topicByPath[out.Articles[i].Path]; len(ids) > 0 {
			out.Articles[i].Topics = ids
		}
	}
	var err error
	out.Vectors, err = buildVectors(ctx, out.Candidates, profile, previous.Vectors)
	if err != nil {
		return Index{}, err
	}
	if out.Vectors != nil {
		out.SimilarityMode = "embedding+lexical"
	}
	out.Neighbors = neighbors(out.Candidates, out.Vectors)
	return out, ctx.Err()
}

func compareCandidate(a, b Candidate) int {
	if a.Score != b.Score {
		return b.Score - a.Score
	}
	if len(a.Evidence) != len(b.Evidence) {
		return len(b.Evidence) - len(a.Evidence)
	}
	return strings.Compare(a.Key, b.Key)
}

func samePaths(a, b []Evidence) bool {
	return slices.EqualFunc(a, b, func(x, y Evidence) bool { return x.Path == y.Path })
}
func containsPhrase(a, b string) bool { return strings.Contains(" "+a+" ", " "+b+" ") }

func buildVectors(ctx context.Context, cs []Candidate, p ModelProfile, old *Vectors) (*Vectors, error) {
	if p.Load == nil || len(cs) < 2 {
		return nil, nil
	}
	key := fmt.Sprintf("%d/%d/%s", ExtractionVersion, ReconciliationVersion, p.Key)
	set := &Vectors{Key: key, Model: p.Model, Values: map[string][]float32{}}
	if old != nil && old.Key == key && old.Model == p.Model && old.Dims > 0 && old.Dims <= maxDims {
		set.Dims = old.Dims
		for _, c := range cs {
			if v := old.Values[c.Key]; len(v) == set.Dims {
				set.Values[c.Key] = v
			}
		}
	}
	if len(set.Values) == len(cs) {
		return set, nil
	}
	e, err := p.Load()
	if err != nil || e == nil || e.Model() != p.Model || e.Dims() < 1 || e.Dims() > maxDims {
		return nil, nil
	}
	if set.Dims != e.Dims() {
		set.Dims = e.Dims()
		clear(set.Values)
	}
	for _, c := range cs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if _, ok := set.Values[c.Key]; ok {
			continue
		}
		v, err := e.Encode(c.Key)
		if err != nil || len(v) != set.Dims {
			continue
		}
		norm := 0.0
		for _, n := range v {
			norm += float64(n) * float64(n)
		}
		if norm > 0 && !math.IsInf(norm, 0) && !math.IsNaN(norm) {
			norm = math.Sqrt(norm)
			normalized := make([]float32, len(v))
			for i, n := range v {
				normalized[i] = float32(float64(n) / norm)
			}
			set.Values[c.Key] = normalized
		}
	}
	if len(set.Values) < 2 {
		return nil, nil
	}
	return set, nil
}

func neighbors(cs []Candidate, vectors *Vectors) map[string][]Similarity {
	out := map[string][]Similarity{}
	tokens := make([]map[string]bool, len(cs))
	for i, c := range cs {
		tokens[i] = wordSet(c.Key)
	}
	for i, a := range cs {
		for j := i + 1; j < len(cs); j++ {
			b := cs[j]
			kind, score := "lexical_similarity", jaccard(tokens[i], tokens[j])
			if vectors != nil {
				x, y := vectors.Values[a.Key], vectors.Values[b.Key]
				if len(x) == vectors.Dims && len(y) == vectors.Dims {
					dot := 0.0
					for k, n := range x {
						dot += float64(n) * float64(y[k])
					}
					if dot >= 0.64 {
						kind, score = "embedding_similarity", min(1, dot)
					}
				}
			}
			if kind == "lexical_similarity" && score < 0.49 {
				continue
			}
			score = math.Round(score*1000) / 1000
			out[a.ID] = append(out[a.ID], Similarity{ID: b.ID, Label: b.Label, Kind: kind, Score: score})
			out[b.ID] = append(out[b.ID], Similarity{ID: a.ID, Label: a.Label, Kind: kind, Score: score})
		}
	}
	for id, ns := range out {
		slices.SortFunc(ns, func(a, b Similarity) int {
			if a.Kind != b.Kind {
				return strings.Compare(a.Kind, b.Kind)
			}
			if a.Score > b.Score {
				return -1
			}
			if a.Score < b.Score {
				return 1
			}
			return strings.Compare(a.ID, b.ID)
		})
		out[id] = ns[:min(MaxNeighbors, len(ns))]
	}
	return out
}
func jaccard(a, b map[string]bool) float64 {
	n := 0
	for w := range a {
		if b[w] {
			n++
		}
	}
	return float64(n) / float64(len(a)+len(b)-n)
}

func hasExplicitTermEvidence(es []Evidence) bool {
	for _, e := range es {
		switch e.Kind {
		case "introduced", "alias_declaration", "relation_subject":
			return true
		}
	}
	return false
}
