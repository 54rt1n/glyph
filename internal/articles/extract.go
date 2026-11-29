package articles

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const PerArticle = 40
const maxMatches = 640
const maxEvidenceBytes = 320

type Evidence struct {
	Path      string `json:"path"`
	LineStart int    `json:"line_start"`
	LineEnd   int    `json:"line_end"`
	ByteStart int    `json:"byte_start"` // 1-based, in the line
	ByteEnd   int    `json:"byte_end"`   // exclusive
	Paragraph int    `json:"paragraph"`
	Kind      string `json:"kind"`
	Excerpt   string `json:"excerpt"`
}

type Phrase struct {
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Score    int      `json:"score"`
	Rank     TermRank `json:"rank"`
	Evidence Evidence `json:"evidence"`
}
type Extraction struct {
	Path      string         `json:"path"`
	Title     string         `json:"title"`
	Phrases   []Phrase       `json:"phrases"`
	Matches   []Phrase       `json:"matches"`
	Aliases   []Alias        `json:"aliases,omitempty"`
	Relations []Relation     `json:"relations,omitempty"`
	Tables    []QualifiedRow `json:"qualified_tables,omitempty"`
}

type token struct {
	word       string
	start, end int
}

func words(s string) []token {
	out := []token{}
	start := -1
	for i, r := range s {
		nextLetter := false
		if r == '-' && i+1 < len(s) {
			next, _ := utf8.DecodeRuneInString(s[i+1:])
			nextLetter = unicode.IsLetter(next)
		}
		if unicode.IsLetter(r) || start >= 0 && (unicode.IsMark(r) || unicode.IsDigit(r) || nextLetter) {
			if start < 0 {
				start = i
			}
		} else if start >= 0 {
			out = append(out, token{strings.ToLower(s[start:i]), start, i})
			start = -1
		}
	}
	if start >= 0 {
		out = append(out, token{strings.ToLower(s[start:]), start, len(s)})
	}
	return out
}

var editorialPhrases = map[string]bool{
	"open questions": true, "related links": true,
	"further reading": true, "source links": true, "read next": true, "table of contents": true,
}

var stop = wordSet(`
a an the and or but nor yet if then else as at by for in into on onto of off to from with without within
above below between through during over under toward around near about across along is are was were be been
being do does did doing done have has had having not no can cannot could may might must shall should would
will who whom whose what which where when why how it its itself they them their themselves he him his she
her we us our ourselves you your yours i me my this that these those there here also only just both each
any all some such many few much more most less least other another same different new next first second
two three four five one e g eg ie etc et al per vs via based including include includes given rather than
because therefore however instead whether while until since before after once use used using uses make
makes made provides provide among according see note notes section chapter introduction conclusion summary
table contents figure figures background discussion references bibliography appendix example examples case
cases say says said likely possible important general relevant specific high low well good small large
often even typically still already now simply current following previous several across work working works
result results finding findings research study studies paper papers report reports show shows showing
documentation docs readme describes describe described documents details detail explains explain explained
compares compare compared treats treat treated requires require required supports support supported
suggest suggestive suggests suggested demonstrates demonstrate states stated covers covered
runs running ran install installed put add adds added including follows learn verify check checks using
become becomes became keep keeps kept change changes changed replace replaces replacing permit permits
read reading establish establishes need needs work works mark marks enable enables rely relies
procedure steps step instructions checklist quickstart overview page pages
develops develop developed connects connected preserve preserves preserved existing retains retain
landscape useful selected evaluated words terms given
questions question explicit observed proposed comparison later early every identifies identify
specifies specify remains remain compares handles considers meant useful example important
candidate candidates support supported specific relevant details describes
actual possibly cannot independently general relative optional whole separate available
`)

func wordSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

func termKey(s string) string {
	v := words(s)
	keys := make([]string, len(v))
	for i, t := range v {
		keys[i] = t.word
	}
	return strings.Join(keys, " ")
}

// Broad domain nouns can anchor compounds without flooding the bare
// unigram list. Claims retain the earlier boundary policy.
var compoundOnly = wordSet("tool tools text source sources evidence branch branches scope account route routes workspace")

func validWord(w string) bool {
	return compoundWord(w) && !compoundOnly[w]
}

func compoundWord(w string) bool {
	return !stop[w] && utf8.RuneCountInString(w) >= 3 && len(w) <= 48 &&
		strings.IndexFunc(w, unicode.IsDigit) < 0
}

var (
	maskNoise        = regexp.MustCompile("`[^`]*`|https?://[^ \\t<>]+|\\[[^]\\r\\n]*\\]\\([^)]*\\)|<[^>]*>")
	introduced       = regexp.MustCompile(`(?i)(?:known as|called|termed)\s+["“]([^"”\r\n]{3,80})["”]|["“]([^"”\r\n]{3,80})["”]\s+(?:means|refers to)\b`)
	emphasis         = regexp.MustCompile(`\*\*([^*\r\n]{3,80})\*\*`)
	procedureHeading = regexp.MustCompile(`(?i)\bstep\s+(?:[0-9]+|one|two|three)\b|^\s*(?:[0-9]+[.)]\s+)?(?:instructions|quickstart|checklist)\b`)
	numbered         = regexp.MustCompile(`^\s*(?:\d+[.)]\s+|[-*+]\s+)`)
)

func masked(s string) string {
	buf := []byte(s)
	for _, loc := range maskNoise.FindAllStringIndex(s, -1) {
		for i := loc[0]; i < loc[1]; i++ {
			buf[i] = ' '
		}
	}
	return string(buf)
}

func evidence(path, line string, n, paragraph, a, b int, kind string) Evidence {
	if len(line) <= maxEvidenceBytes {
		a, b = 0, len(line)
	} else {
		a = max(0, a-80)
		for a > 0 && !utf8.RuneStart(line[a]) {
			a--
		}
		b = min(len(line), a+maxEvidenceBytes)
		for b < len(line) && !utf8.RuneStart(line[b]) {
			b--
		}
	}
	return Evidence{Path: path, LineStart: n, LineEnd: n, ByteStart: a + 1, ByteEnd: b + 1, Paragraph: paragraph, Kind: kind, Excerpt: line[a:b]}
}

type hit struct {
	Phrase
	body, structural, lastLine int
	early                      int
	length                     int
	strong                     bool
	technical                  bool
}

func Extract(in Input) Extraction {
	out := Extraction{Path: in.Path, Title: strings.TrimSuffix(filepath.Base(in.Path), filepath.Ext(in.Path)), Phrases: []Phrase{}}
	hits := map[string]hit{}
	paragraph, lineNo, fenceLen, skipLevel := 0, 0, 0, 0
	var fence byte
	inParagraph, hasTitle, frontMatter, comment := false, false, false, false
	lines := strings.Split(in.Text, "\n")
	var tableHeaders tableState
	var occurrences []rankOccurrence
	for i, raw := range lines {
		lineNo = i + 1
		t := strings.TrimSpace(strings.TrimPrefix(raw, "\ufeff"))
		if lineNo == 1 && t == "---" && strings.EqualFold(filepath.Ext(in.Path), ".md") {
			frontMatter = true
			continue
		}
		if frontMatter {
			if t == "---" || t == "..." {
				frontMatter = false
			}
			// Treat only an opening metadata block, not all content after a
			// malformed fence, as boilerplate.
			if lineNo < 64 {
				continue
			}
			frontMatter = false
		}
		if len(t) >= 3 && (t[0] == '`' || t[0] == '~') {
			num := 0
			for num < len(t) && t[num] == t[0] {
				num++
			}
			if num >= 3 {
				if fenceLen == 0 {
					fence, fenceLen = t[0], num
					inParagraph = false
				} else if fence == t[0] && num >= fenceLen && strings.TrimSpace(t[num:]) == "" {
					fenceLen = 0
				}
				continue
			}
		}
		if fenceLen > 0 {
			continue
		}
		if comment || strings.HasPrefix(t, "<!--") {
			comment = !strings.Contains(t, "-->")
			inParagraph = false
			continue
		}
		if t == "" {
			inParagraph = false
			continue
		}
		if strings.HasPrefix(t, "<!--") || strings.HasPrefix(t, "[!") ||
			strings.HasPrefix(t, "---") || strings.HasPrefix(t, "===") {
			continue
		}
		level := 0
		for level < len(t) && t[level] == '#' {
			level++
		}
		kind, section := "prose", t
		if level > 0 && level <= 6 && level < len(t) && t[level] == ' ' {
			if skipLevel > 0 && level <= skipLevel {
				skipLevel = 0
			}
			if skipLevel > 0 {
				continue
			}
			section = strings.TrimSpace(strings.TrimRight(strings.TrimSpace(t[level:]), "#"))
			if level > 1 && procedureHeading.MatchString(section) {
				inParagraph = false
				continue
			}
			low := strings.ToLower(section)
			if low == "contents" || low == "table of contents" || low == "navigation" || low == "related links" || low == "references" || low == "bibliography" || strings.Contains(low, "source links") || low == "read next" {
				skipLevel = level
				continue
			}
			// When table contents are excluded, don't nominate a caption
			// immediately followed by a Markdown table as a topic seed.
			if level > 1 {
				tableCaption := false
				for _, next := range lines[lineNo:min(len(lines), lineNo+4)] {
					next = strings.TrimSpace(next)
					if next == "" {
						continue
					}
					tableCaption = strings.HasPrefix(next, "|")
					break
				}
				if tableCaption {
					inParagraph = false
					continue
				}
			}
			kind = "heading"
			if level == 1 && !hasTitle && section != "" {
				kind = "title"
				out.Title = section
				hasTitle = true
			}
			inParagraph = false
		}
		if skipLevel > 0 {
			continue
		}
		// Skip navigation link-only lines without discarding authored prose or lists.
		bare := strings.TrimSpace(numbered.ReplaceAllString(section, ""))
		if strings.HasPrefix(bare, "[") && strings.HasSuffix(bare, ")") && strings.Count(bare, "](") == 1 {
			continue
		}
		if !inParagraph {
			paragraph++
			inParagraph = true
		}
		clean := masked(raw)
		// Bound token work per line; the entire source is still hashed.
		if len(clean) > 8192 {
			end := 8192
			for !utf8.RuneStart(clean[end]) {
				end--
			}
			clean = clean[:end]
		}
		table := strings.HasPrefix(t, "|")
		tableStart, tableEnd := 0, 0
		var columns []QualifiedColumn
		if table {
			var skip bool
			columns, skip = tableHeaders.observe(in.Path, lines, lineNo, paragraph)
			if skip {
				continue
			}
			cellStart := strings.Index(clean, "|") + 1
			if end := strings.Index(clean[cellStart:], "|"); end >= 0 {
				cell, delta := trimmedSpan(clean[cellStart : cellStart+end])
				tableStart, tableEnd = cellStart+delta, cellStart+delta+len(cell)
			}
			if tableEnd > tableStart && strings.HasPrefix(clean[tableStart:tableEnd], "**") && strings.HasSuffix(clean[tableStart:tableEnd], "**") && tableEnd-tableStart > 4 {
				tableStart += 2
				tableEnd -= 2
			}
			if tableEnd > tableStart {
				piece := clean[tableStart:tableEnd]
				if at := strings.Index(piece, " ("); at > 0 {
					tableEnd = tableStart + at
				}
			}
			if i+1 < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i+1]), "|---") {
				continue
			}
			if tableEnd <= tableStart {
				continue
			}
			kind = "table_term"
		}

		occurrences = occurrences[:0]
		add := func(a, b int, sourceKind string, boost int, explicit bool) bool {
			label := raw[a:b]
			ws := words(label)
			if len(ws) == 0 || len(ws) > 5 || len(label) > 92 ||
				ws[0].start != 0 || ws[len(ws)-1].end != len(label) {
				return false
			}
			if len(ws) == 1 && compoundOnly[ws[0].word] && !explicit {
				return false
			}
			for i, w := range ws {
				if i > 0 && strings.TrimSpace(label[ws[i-1].end:w.start]) != "" {
					return false
				}
				if !compoundWord(w.word) && !(i > 0 && i < len(ws)-1 && (w.word == "of" || w.word == "and")) {
					return false
				}
			}
			key := termKey(label)
			if editorialPhrases[key] {
				return false
			}
			h, exists := hits[key]
			if !exists && len(hits) >= 24000 {
				return false
			}
			if boost > h.structural || !exists {
				h.Phrase = Phrase{Key: key, Label: label, Evidence: evidence(in.Path, raw, lineNo, paragraph, a, b, sourceKind)}
				h.structural = boost
				h.length = len(ws)
			}
			h.strong = h.strong || explicit
			if len(label) >= 3 && len(label) <= 12 && len(ws) == 1 && strings.ToUpper(label) != strings.ToLower(label) &&
				(strings.ToUpper(label) == label || strings.ToUpper(label[:2]) == label[:2] && strings.ToLower(label) != label) {
				h.technical = true
			}
			if kind == "prose" && lineNo <= 12 && paragraph <= 6 {
				h.early = 5
			}
			if kind == "prose" && h.lastLine != lineNo {
				h.body = min(h.body+1, 9)
				h.lastLine = lineNo
			}
			hits[key] = h
			occurrences = append(occurrences, rankOccurrence{key: key, start: a, end: b})
			return true
		}
		if table {
			if w := len(words(clean[tableStart:tableEnd])); w >= 1 && w <= 3 {
				cell := clean[tableStart:tableEnd]
				if !strings.Contains(cell, "---") {
					if add(tableStart, tableEnd, "table_term", 12, false) && len(columns) > 0 && len(out.Tables) < maxQualifiedRows {
						out.Tables = append(out.Tables, qualifiedRow(in.Path, raw, raw[tableStart:tableEnd], lineNo, paragraph, columns))
					}
				}
			}
			accumulateOccurrences(hits, occurrences)
			continue
		}
		boost := 0
		switch kind {
		case "title":
			boost = 13
		case "heading":
			boost = 7
		}
		if boost > 0 {
			// Titles supply term evidence, but do not publish whole verbose
			// titles. A short clean heading prefix is allowed as one chunk.
			head, _, _ := strings.Cut(section, ":")
			head = strings.TrimSpace(numbered.ReplaceAllString(head, ""))
			if len(words(head)) <= 3 {
				if at := strings.Index(clean, head); at >= 0 {
					add(at, at+len(head), kind, boost+2, false)
				}
			}
		}
		for _, loc := range introduced.FindAllStringSubmatchIndex(clean, -1) {
			for k := 2; k < len(loc); k += 2 {
				if loc[k] >= 0 {
					add(loc[k], loc[k+1], "introduced", 14, true)
				}
			}
		}
		for _, loc := range emphasis.FindAllStringSubmatchIndex(clean, -1) {
			add(loc[2], loc[3], "emphasis", 17, false)
		}
		if kind == "prose" {
			out.Aliases = appendClaims(out.Aliases, extractAliases(in.Path, raw, clean, lineNo, paragraph), maxClaimsPerArticle)
			out.Relations = appendClaims(out.Relations, extractRelations(in.Path, raw, clean, lineNo, paragraph), maxClaimsPerArticle)
			for _, a := range out.Aliases {
				if a.Evidence.LineStart == lineNo {
					add(a.Term.ByteStart-1, a.Term.ByteEnd-1, "alias_declaration", 15, true)
				}
			}
			for _, rel := range out.Relations {
				if rel.Evidence.LineStart == lineNo {
					add(rel.Subject.ByteStart-1, rel.Subject.ByteEnd-1, "relation_subject", 14, true)
				}
			}
		}
		ts := words(clean)
		for i := range ts {
			if !compoundWord(ts[i].word) {
				continue
			}
			add(ts[i].start, ts[i].end, kind, max(0, boost-3), false)
			for j := i + 1; j < len(ts) && j <= i+2; j++ {
				sep := clean[ts[j-1].end:ts[j].start]
				if strings.TrimSpace(sep) != "" || len(sep) > 3 {
					break
				}
				if !compoundWord(ts[j].word) {
					if ts[j].word == "of" && j == i+1 {
						continue
					}
					break
				}
				extra := 0
				if kind == "title" && (i == 0 || !compoundWord(ts[i-1].word) || strings.TrimSpace(clean[ts[i-1].end:ts[i].start]) != "") &&
					(j+1 == len(ts) || !compoundWord(ts[j+1].word) || strings.TrimSpace(clean[ts[j].end:ts[j+1].start]) != "") {
					extra = 9
				}
				add(ts[i].start, ts[j].end, kind, boost+extra, false)
			}
		}
		accumulateOccurrences(hits, occurrences)
	}
	out.Matches = []Phrase{}
	for _, h := range hits {
		h.Score = h.structural + min(h.body, 5)*2 + max(0, h.body-5) + min(12, 7*(h.length-1)) + h.early
		if h.Evidence.Kind == "table_term" && h.body == 0 {
			h.Score -= 13
		}
		if h.technical && h.body > 0 {
			h.Score += 5
		}
		if h.length == 1 && !h.strong && h.Evidence.Kind == "title" {
			h.Score -= 6
		}
		if h.length == 1 && !h.strong {
			if strings.HasSuffix(h.Key, "ly") || strings.HasSuffix(h.Key, "able") || strings.HasSuffix(h.Key, "ible") || strings.HasSuffix(h.Key, "ive") {
				h.Score -= 6
			}
		}
		if h.length == 1 && h.body >= 3 {
			h.Score += 3
		}
		h.Rank.Base = h.Score
		if n := h.Rank.Nested + h.Rank.Independent; n > 0 {
			h.Rank.Penalty = 6 * h.Rank.Nested / n
		}
		h.Score = h.Rank.score()
		out.Matches = append(out.Matches, h.Phrase)
		if h.strong || h.body >= 2 && h.length > 1 || h.body >= 3 || h.structural > 0 && (h.length > 1 || h.body > 0) {
			out.Phrases = append(out.Phrases, h.Phrase)
		}
	}
	slices.SortFunc(out.Phrases, compareLocalPhrase)
	slices.SortFunc(out.Matches, compareLocalPhrase)
	out.Phrases = out.Phrases[:min(len(out.Phrases), PerArticle)]
	out.Matches = out.Matches[:min(len(out.Matches), maxMatches)]
	return out
}

func compareLocalPhrase(a, b Phrase) int {
	if a.Score != b.Score {
		return b.Score - a.Score
	}
	if a.Evidence.LineStart != b.Evidence.LineStart {
		return a.Evidence.LineStart - b.Evidence.LineStart
	}
	return strings.Compare(a.Key, b.Key)
}
