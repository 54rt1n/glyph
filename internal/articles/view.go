package articles

import (
	"slices"
	"strings"
)

type Page[T any] struct {
	Total int `json:"total"`
	Items []T `json:"items"`
}

func paginate[T any](all []T, offset, limit int) Page[T] {
	start := min(len(all), offset)
	return Page[T]{Total: len(all), Items: append([]T{}, all[start:start+min(limit, len(all)-start)]...)}
}

type Pin struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	SourceCount int    `json:"source_count"`
	Kind        string `json:"kind"`
	Score       int    `json:"score,omitempty"`
}

type Scope struct {
	Pin
	Path        string   `json:"path"`
	Alternative string   `json:"alternative,omitempty"`
	Evidence    Evidence `json:"evidence"`
}

type Membership struct {
	Path         string    `json:"path"`
	Title        string    `json:"title,omitempty"`
	Status       string    `json:"status"`
	Topics       Page[Pin] `json:"topics"`
	SharedTopics Page[Pin] `json:"shared_topics"`
	PhraseCount  int       `json:"phrase_count"`
}

type Detail struct {
	Pin
	Contexts      string             `json:"contexts,omitempty"`
	Evidence      Page[Evidence]     `json:"evidence"`
	Mentions      Page[Scope]        `json:"mentions"`
	Aliases       Page[Alias]        `json:"aliases"`
	Neighbors     Page[Similarity]   `json:"neighbors"`
	QualifiedRows Page[QualifiedRow] `json:"qualified_rows"`
	Ranking       Page[SourceRank]   `json:"ranking"`
	CandidateID   string             `json:"candidate_id,omitempty"`
}

type Report struct {
	Query          string            `json:"query,omitempty"`
	Revision       int64             `json:"revision"`
	Status         string            `json:"status"`
	Registered     int               `json:"registered"`
	Processed      int               `json:"processed"`
	EmbeddingModel string            `json:"embedding_model,omitempty"`
	EmbeddingDims  int               `json:"embedding_dims,omitempty"`
	SimilarityMode string            `json:"similarity_mode"`
	Offset         int               `json:"offset"`
	Limit          int               `json:"limit"`
	NextOffset     *int              `json:"next_offset,omitempty"`
	Candidates     Page[Pin]         `json:"candidates"`
	Topics         Page[Pin]         `json:"topics"`
	Articles       *Page[Membership] `json:"articles,omitempty"`
	Relations      Page[Relation]    `json:"relation_candidates"`
	Ambiguities    Page[Scope]       `json:"ambiguities"`
	SourceIssues   Page[Source]      `json:"source_issues"`
	Detail         *Detail           `json:"detail,omitempty"`
}

const (
	candidateKind = "article_phrase_candidate"
	topicKind     = "shared_phrase_topic"
	mentionKind   = "source_local_mention"
)

func cp(c Candidate) Pin {
	return Pin{ID: c.ID, Label: c.Label, SourceCount: len(c.Evidence), Kind: candidateKind, Score: c.Score}
}
func tp(t Topic) Pin {
	return Pin{ID: t.ID, Label: t.Label, SourceCount: len(t.Evidence), Kind: topicKind}
}
func scope(key, label string, ev Evidence) Scope {
	return Scope{Pin: Pin{ID: idFor("m", ev.Path+"\x00"+key), Label: label, SourceCount: 1, Kind: mentionKind}, Path: ev.Path, Evidence: ev}
}

func (idx *Index) Report(rev int64, mode, term string, offset, limit int) (r Report) {
	r = Report{Revision: rev, Status: mode, Offset: offset, Limit: limit, SimilarityMode: "lexical",
		Candidates: paginate([]Pin{}, 0, 0), Topics: paginate([]Pin{}, 0, 0), SourceIssues: paginate([]Source{}, 0, 0),
		Relations: paginate([]Relation{}, 0, 0), Ambiguities: paginate([]Scope{}, 0, 0)}
	var totals []int
	defer func() {
		for _, n := range totals {
			if n > offset && n-offset > limit {
				next := offset + limit
				r.NextOffset = &next
				return
			}
		}
	}()
	if idx == nil {
		if mode == "articles" {
			p := paginate([]Membership{}, 0, 0)
			r.Articles = &p
		}
		if mode == "show" {
			r.Status = "not_found"
		}
		return r
	}
	r.Registered, r.SimilarityMode = len(idx.Articles), idx.SimilarityMode
	if idx.Vectors != nil {
		r.EmbeddingModel, r.EmbeddingDims = idx.Vectors.Model, idx.Vectors.Dims
	}
	issues := []Source{}
	for _, a := range idx.Articles {
		if a.Status == "ready" {
			r.Processed++
		} else {
			issues = append(issues, a.Source)
		}
	}
	r.SourceIssues = paginate(issues, offset, limit)
	totals = append(totals, len(issues))

	setRelations := func(rs []Relation) {
		r.Relations = paginate(rs, offset, limit)
		totals = append(totals, len(rs))
	}
	showTerm := func(pin Pin, key, path string, ms []Scope, es []Evidence, ns []Similarity) {
		r.Status = "candidate"
		if path != "" {
			r.Status = "mention"
		}
		as := []Alias{}
		for _, a := range idx.Aliases {
			if termKey(a.Term.Text) == key && (path == "" || a.Evidence.Path == path) {
				as = append(as, a)
			}
		}
		r.Detail = &Detail{Pin: pin, Evidence: paginate(es, offset, limit), Neighbors: paginate(ns, offset, limit),
			Mentions: paginate(ms, offset, limit), Aliases: paginate(as, offset, limit)}
		rows := []QualifiedRow{}
		for _, row := range idx.Tables {
			if row.Key == key && (path == "" || row.Evidence.Path == path) {
				rows = append(rows, row)
			}
		}
		r.Detail.QualifiedRows = paginate(rows, offset, limit)
		ranks := []SourceRank{}
		for _, c := range idx.Candidates {
			if c.Key != key {
				continue
			}
			for _, rank := range c.Ranks {
				if path == "" || path == rank.Path {
					ranks = append(ranks, rank)
				}
			}
			break
		}
		if len(ranks) == 0 && path != "" {
			for _, a := range idx.Articles {
				if a.Path != path {
					continue
				}
				for _, p := range a.Salient {
					if p.Key == key {
						ranks = append(ranks, SourceRank{Path: path, TermRank: p.Rank})
						break
					}
				}
				break
			}
		}
		r.Detail.Ranking = paginate(ranks, offset, limit)
		totals = append(totals, len(rows), len(ranks))
		if len(ms) > 1 {
			r.Detail.Contexts = "shared wording; identity of meaning not established"
		}
		if path != "" {
			r.Detail.Contexts = "source-local mention; sense not globally resolved"
		}
		totals = append(totals, len(es), len(ns), len(ms), len(as))
		rs := []Relation{}
		for _, rel := range idx.Relations {
			if (path == "" || rel.Evidence.Path == path) && (termKey(rel.Subject.Text) == key || termKey(rel.Object.Text) == key) {
				rs = append(rs, rel)
			}
		}
		setRelations(rs)
	}
	aliasScopes := func(key string) []Scope {
		ms := []Scope{}
		seen := map[string]bool{}
		for _, a := range idx.Aliases {
			if termKey(a.Alternative.Text) != key {
				continue
			}
			sc := scope(termKey(a.Term.Text), a.Term.Text, a.Evidence)
			sc.Alternative = a.Alternative.Text
			if !seen[sc.ID] {
				seen[sc.ID] = true
				ms = append(ms, sc)
			}
		}
		return ms
	}
	switch mode {
	case "articles":
		pins := map[string]Pin{}
		for _, t := range idx.Topics {
			pins[t.ID] = tp(t)
		}
		a := []Membership{}
		for _, src := range paginate(idx.Articles, offset, limit).Items {
			local, shared := []Pin{}, []Pin{}
			for _, p := range src.Salient {
				c := scope(p.Key, p.Label, p.Evidence).Pin
				c.Kind = "article_salient_topic"
				local = append(local, c)
			}
			for _, id := range src.Topics {
				shared = append(shared, pins[id])
			}
			a = append(a, Membership{Path: src.Path, Title: src.Title, Status: src.Status, Topics: paginate(local, 0, limit), SharedTopics: paginate(shared, 0, limit), PhraseCount: src.PhraseCount})
		}
		r.Articles = &Page[Membership]{Total: len(idx.Articles), Items: a}
		totals = append(totals, len(idx.Articles))
	case "show":
		key := termKey(term)
		if strings.HasPrefix(term, "m-") {
			for _, article := range idx.Articles {
				for _, p := range article.Salient {
					sc := scope(p.Key, p.Label, p.Evidence)
					if sc.ID == term {
						showTerm(sc.Pin, p.Key, sc.Path, nil, []Evidence{sc.Evidence}, nil)
						return r
					}
				}
			}
			for _, a := range idx.Aliases {
				key := termKey(a.Term.Text)
				sc := scope(key, a.Term.Text, a.Evidence)
				if sc.ID == term {
					showTerm(sc.Pin, key, sc.Path, nil, []Evidence{sc.Evidence}, nil)
					return r
				}
			}
			for _, c := range idx.Candidates {
				for _, e := range c.Evidence {
					sc := scope(c.Key, c.Label, e)
					if sc.ID == term {
						showTerm(sc.Pin, c.Key, sc.Path, nil, []Evidence{sc.Evidence}, nil)
						return r
					}
				}
			}
		}
		scoped := aliasScopes(key)
		if len(scoped) > 1 {
			r.Status, r.Query = "ambiguous_alias", term
			r.Ambiguities = paginate(scoped, offset, limit)
			totals = append(totals, len(scoped))
			return r
		}
		for _, t := range idx.Topics {
			if t.ID == term {
				r.Status = "topic"
				r.Detail = &Detail{Pin: tp(t), Evidence: paginate(t.Evidence, offset, limit), Neighbors: paginate([]Similarity{}, 0, 0), CandidateID: t.CandidateID}
				totals = append(totals, len(t.Evidence))
				return r
			}
		}
		for _, c := range idx.Candidates {
			if c.ID != term && c.Key != key && !strings.EqualFold(c.Label, term) {
				continue
			}
			ms := []Scope{}
			for _, e := range c.Evidence {
				ms = append(ms, scope(c.Key, c.Label, e))
			}
			showTerm(cp(c), c.Key, "", ms, c.Evidence, idx.Neighbors[c.ID])
			return r
		}
		if len(scoped) == 1 {
			sc := scoped[0]
			showTerm(sc.Pin, termKey(sc.Label), sc.Path, nil, []Evidence{sc.Evidence}, nil)
			return r
		}
		seenTables := map[string]bool{}
		scopes := []Scope{}
		for _, row := range idx.Tables {
			sc := scope(row.Key, row.Label, row.Evidence)
			if sc.ID == term {
				showTerm(sc.Pin, row.Key, sc.Path, nil, nil, nil)
				return r
			}
			if (row.Key == key || idFor("a", row.Key) == term) && !seenTables[sc.Path] {
				seenTables[sc.Path] = true
				scopes = append(scopes, sc)
			}
		}
		if len(scopes) > 0 {
			key = termKey(scopes[0].Label)
		}
		if len(scopes) == 1 {
			sc := scopes[0]
			showTerm(sc.Pin, key, sc.Path, nil, nil, nil)
			return r
		}
		if len(scopes) > 1 {
			showTerm(Pin{ID: idFor("a", key), Label: scopes[0].Label, Kind: "qualified_table_lookup", SourceCount: len(scopes)}, key, "", scopes, nil, nil)
			return r
		}
		r.Status = "not_found"
	default:
		cs, ts := []Pin{}, []Pin{}
		for _, c := range paginate(idx.Candidates, offset, limit).Items {
			cs = append(cs, cp(c))
		}
		for _, t := range paginate(idx.Topics, offset, limit).Items {
			ts = append(ts, tp(t))
		}
		r.Candidates = Page[Pin]{Total: len(idx.Candidates), Items: cs}
		r.Topics = Page[Pin]{Total: len(idx.Topics), Items: ts}
		totals = append(totals, len(idx.Candidates), len(idx.Topics))
		setRelations(idx.Relations)
		keys := []string{}
		seen := map[string]bool{}
		for _, a := range idx.Aliases {
			if k := termKey(a.Alternative.Text); !seen[k] {
				seen[k] = true
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		ms := []Scope{}
		for _, k := range keys {
			if x := aliasScopes(k); len(x) > 1 {
				ms = append(ms, x...)
			}
		}
		r.Ambiguities = paginate(ms, offset, limit)
		totals = append(totals, len(ms))
	}
	return r
}
