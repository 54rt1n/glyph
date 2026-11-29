package store

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
)

type TopicQuery struct {
	Tag         string
	TagSet      bool
	Untagged    bool
	AllTags     bool
	GlyphID     string
	Offset      int
	Limit       int
	Connections int
}

type AuthoredEntry struct {
	ID            string   `json:"id"`
	Summary       string   `json:"summary"`
	SummarySource string   `json:"summary_source,omitempty"`
	Type          string   `json:"type,omitempty"`
	Starred       bool     `json:"starred"`
	Tags          []string `json:"tags,omitempty"`
}

type AuthoredConnection struct {
	ID   string        `json:"id"`
	From AuthoredEntry `json:"from"`
	To   AuthoredEntry `json:"to"`
	Kind string        `json:"kind"`
}

type AuthoredTopic struct {
	Tag      string `json:"tag"`
	Untagged bool   `json:"untagged,omitempty"`
	Count    int    `json:"count"`
}
type AuthoredPreview struct {
	AuthoredTopic
	Entries []AuthoredEntry `json:"entries"`
}

type TopicReport struct {
	Workspace           string               `json:"workspace"`
	View                string               `json:"view"`
	GlyphCount          int                  `json:"glyph_count"`
	LinkCount           int                  `json:"link_count"`
	UntaggedCount       int                  `json:"untagged_count"`
	HiddenTagCount      int                  `json:"hidden_tag_count"`
	AllTags             bool                 `json:"all_tags"`
	TopicCount          int                  `json:"topic_count"`
	Topics              []AuthoredTopic      `json:"topics"`
	Previews            []AuthoredPreview    `json:"previews"`
	Focus               *AuthoredTopic       `json:"focus,omitempty"`
	Entries             []AuthoredEntry      `json:"entries"`
	EntryCount          int                  `json:"entry_count"`
	Connections         []AuthoredConnection `json:"connections"`
	EligibleConnections int                  `json:"eligible_connections"`
	ConnectionLimit     int                  `json:"connection_limit"`
	Offset              int                  `json:"offset"`
	Limit               int                  `json:"limit"`
	NextOffset          *int                 `json:"next_offset,omitempty"`
}

var batchTag = regexp.MustCompile(`^[A-Z][0-9]+$`)

func hideTopicTag(tag string) bool {
	switch tag {
	case "research", "proposal", "open-question", "current", "decision":
		return true
	}
	return batchTag.MatchString(tag)
}

// AuthoredTopics is a read-only report over one SQLite snapshot. It does
// not touch either generated cache or reinterpret the authored tags/edges.
func (s *Store) AuthoredTopics(ctx context.Context, workspace string, q TopicQuery) (r TopicReport, err error) {
	r = TopicReport{Workspace: workspace, View: "topics", Offset: q.Offset, Limit: q.Limit, AllTags: q.AllTags,
		Topics: []AuthoredTopic{}, Previews: []AuthoredPreview{}, Entries: []AuthoredEntry{},
		Connections: []AuthoredConnection{}, ConnectionLimit: q.Connections}
	err = s.ontologyRead(ctx, func(db queryer) error {
		if err := db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM glyphs), (SELECT count(*) FROM edges),
			(SELECT count(*) FROM glyphs g WHERE NOT EXISTS(SELECT 1 FROM glyph_tags t WHERE t.glyph_id=g.id))`).
			Scan(&r.GlyphCount, &r.LinkCount, &r.UntaggedCount); err != nil {
			return err
		}
		if r.GlyphCount == 0 && !q.TagSet && !q.Untagged && q.GlyphID == "" {
			return nil
		}
		all, err := queryAuthoredTags(ctx, db)
		if err != nil {
			return err
		}
		visible := []AuthoredTopic{}
		for _, t := range all {
			if !q.AllTags && hideTopicTag(t.Tag) {
				r.HiddenTagCount++
				continue
			}
			visible = append(visible, t)
		}
		r.TopicCount = len(visible)
		var linkEntries []AuthoredEntry
		switch {
		case q.GlyphID != "":
			r.View = "glyph"
			r.Entries, err = queryTopicEntries(ctx, db, "g.id = ?", []any{q.GlyphID}, 0, 1)
			r.EntryCount = len(r.Entries)
			linkEntries = r.Entries
		case q.TagSet || q.Untagged:
			r.View = "topic"
			r.Focus = &AuthoredTopic{Tag: q.Tag, Untagged: q.Untagged}
			if q.Untagged {
				r.Focus.Count = r.UntaggedCount
			} else {
				for _, t := range all {
					if t.Tag == q.Tag {
						r.Focus.Count = t.Count
						break
					}
				}
			}
			r.EntryCount = r.Focus.Count
			cond, args := topicPredicate(*r.Focus)
			r.Entries, err = queryTopicEntries(ctx, db, cond, args, q.Offset, q.Limit)
			linkEntries = r.Entries
			r.NextOffset = topicNext(r.EntryCount, q.Offset, q.Limit)
		default:
			start := min(q.Offset, len(visible))
			r.Topics = append(r.Topics, visible[start:start+min(q.Limit, len(visible)-start)]...)
			r.NextOffset = topicNext(r.TopicCount, q.Offset, q.Limit)
			previewTopics := r.Topics[:min(4, len(r.Topics))]
			if len(visible) == 0 && r.UntaggedCount > 0 && q.Offset == 0 {
				previewTopics = []AuthoredTopic{{Untagged: true, Count: r.UntaggedCount}}
			}
			for _, t := range previewTopics {
				cond, args := topicPredicate(t)
				entries, e := queryTopicEntries(ctx, db, cond, args, 0, 2)
				if e != nil {
					return e
				}
				r.Previews = append(r.Previews, AuthoredPreview{AuthoredTopic: t, Entries: entries})
				linkEntries = append(linkEntries, entries...)
			}
		}
		if err != nil {
			return err
		}
		r.Connections, r.EligibleConnections, err = queryTopicConnections(ctx, db, linkEntries, q.Connections)
		return err
	})
	return r, err
}

func topicNext(total, offset, limit int) *int {
	if total > offset && total-offset > limit {
		n := offset + limit
		return &n
	}
	return nil
}

func queryAuthoredTags(ctx context.Context, db queryer) ([]AuthoredTopic, error) {
	rows, err := db.QueryContext(ctx, `SELECT tag, count(*) AS n FROM glyph_tags GROUP BY tag ORDER BY n DESC, tag`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ts []AuthoredTopic
	for rows.Next() {
		var t AuthoredTopic
		if err := rows.Scan(&t.Tag, &t.Count); err != nil {
			return nil, err
		}
		ts = append(ts, t)
	}
	return ts, rows.Err()
}

func topicPredicate(t AuthoredTopic) (string, []any) {
	if t.Untagged {
		return "NOT EXISTS (SELECT 1 FROM glyph_tags t WHERE t.glyph_id=g.id)", nil
	}
	return "EXISTS (SELECT 1 FROM glyph_tags t WHERE t.glyph_id=g.id AND t.tag=?)", []any{t.Tag}
}

const entryColumns = `g.id, COALESCE(g.summary,''), CASE WHEN trim(COALESCE(g.summary,''))='' THEN g.body ELSE '' END,
                         COALESCE(g.type,''), g.starred`

func fillTopicSummary(e *AuthoredEntry, body string) {
	if strings.TrimSpace(e.Summary) != "" {
		e.SummarySource = "summary"
		return
	}
	e.Summary = ""
	for line := range strings.SplitSeq(body, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			e.Summary, e.SummarySource = line, "first_body_line"
			return
		}
	}
}

func queryTopicEntries(ctx context.Context, db queryer, cond string, args []any, offset, limit int) ([]AuthoredEntry, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+entryColumns+`, (SELECT json_group_array(tag ORDER BY tag) FROM glyph_tags WHERE glyph_id = g.id)
		FROM glyphs g WHERE `+cond+`
		ORDER BY g.starred DESC,g.id LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := []AuthoredEntry{}
	for rows.Next() {
		var e AuthoredEntry
		var body, tags string
		if err := rows.Scan(&e.ID, &e.Summary, &body, &e.Type, &e.Starred, &tags); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(tags), &e.Tags); err != nil {
			return nil, err
		}
		fillTopicSummary(&e, body)
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

func queryTopicConnections(ctx context.Context, db queryer, entries []AuthoredEntry, limit int) ([]AuthoredConnection, int, error) {
	out := []AuthoredConnection{}
	args := []any{}
	seen := map[string]bool{}
	for _, e := range entries {
		if !seen[e.ID] {
			seen[e.ID] = true
			args = append(args, e.ID)
		}
	}
	if len(args) == 0 {
		return out, 0, nil
	}
	values := strings.Repeat("(?)"+",", len(args))
	cte := `WITH picked(id) AS (VALUES ` + strings.TrimSuffix(values, ",") + `), touching(id) AS (
		SELECT e.id FROM edges e JOIN picked p ON p.id=e.src
		UNION
		SELECT e.id FROM edges e JOIN picked p ON p.id=e.dst
	) `
	var total int
	if err := db.QueryRowContext(ctx, cte+"SELECT count(*) FROM touching", args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if limit == 0 || total == 0 {
		return out, total, nil
	}
	a, b := strings.ReplaceAll(entryColumns, "g.", "a."), strings.ReplaceAll(entryColumns, "g.", "b.")
	rows, err := db.QueryContext(ctx, cte+`SELECT e.id,e.rel, `+a+`, `+b+`
		FROM touching x JOIN edges e ON x.id=e.id
		JOIN glyphs a ON a.id=e.src JOIN glyphs b ON b.id=e.dst
		ORDER BY (e.src IN picked AND e.dst IN picked) DESC, e.src, e.dst, e.rel, e.id LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var e AuthoredConnection
		var left, right string
		if err := rows.Scan(&e.ID, &e.Kind, &e.From.ID, &e.From.Summary, &left, &e.From.Type, &e.From.Starred,
			&e.To.ID, &e.To.Summary, &right, &e.To.Type, &e.To.Starred); err != nil {
			return nil, 0, err
		}
		fillTopicSummary(&e.From, left)
		fillTopicSummary(&e.To, right)
		out = append(out, e)
	}
	return out, total, rows.Err()
}
