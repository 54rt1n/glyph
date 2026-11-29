package articles

import (
	"regexp"
	"strings"
	"unicode"
)

const maxClaimsPerArticle = 12

// Span positions are one-based byte columns (exclusive end), in the
// sentence's source line. Their Text is the exact surface occurrence.
type Span struct {
	Text      string `json:"text"`
	ByteStart int    `json:"byte_start"`
	ByteEnd   int    `json:"byte_end"`
}

type Alias struct {
	Term        Span     `json:"term"`
	Alternative Span     `json:"alternative"`
	Method      string   `json:"method"`
	Evidence    Evidence `json:"evidence"`
}

type Relation struct {
	Kind     string   `json:"kind"`
	Method   string   `json:"method"`
	Subject  Span     `json:"subject"`
	Object   Span     `json:"object"`
	Evidence Evidence `json:"evidence"`
}

func appendClaims[T any](dst, src []T, cap int) []T {
	return append(dst, src[:min(len(src), cap-len(dst))]...)
}

var (
	sentencePattern = regexp.MustCompile(`[^.!?]+[.!?]?`)
	qualified       = regexp.MustCompile(`(?i)\b(?:not|never|no|neither|may|might|could|would|should|perhaps|possibly|probably|allegedly|reportedly|if|unless|according to|claims that|said that)\b`)
	cleanSentence   = regexp.MustCompile(`^[\pL\pM\pN \t-]+[.]?$`)
	isaCue          = regexp.MustCompile(`(?i)\s+is a (?:kind|type|subtype) of\s+`)
	definitionCue   = regexp.MustCompile(`(?i)\s+means\s+`)
	exampleCue      = regexp.MustCompile(`(?i)\s+such as\s+`)
	predicate       = regexp.MustCompile(`(?i)\s+(?:are|is|were|was|have|has|require|requires|contain|contains|appear|appears)\s+`)
	and             = regexp.MustCompile(`(?i)\s+and\s+`)
	determiner      = regexp.MustCompile(`(?i)^(?:a|an|the)\s+`)
	acronym         = regexp.MustCompile(`\(([A-Z][A-Z0-9]{1,7})\)`)
	explicitAlias   = regexp.MustCompile(`(?i)["“]([^"”]{3,70})["”]\s+(?:is another name for|is an alias for)\s+["“]([^"”]{3,70})["”]`)
)

func trimmedSpan(s string) (string, int) {
	trim := strings.TrimLeftFunc(s, unicode.IsSpace)
	return strings.TrimRightFunc(trim, unicode.IsSpace), len(s) - len(trim)
}

func makeSpan(raw string, a, b int) Span {
	s, delta := trimmedSpan(raw[a:b])
	a += delta
	if m := determiner.FindStringIndex(s); m != nil {
		s = s[m[1]:]
		a += m[1]
	}
	return Span{Text: s, ByteStart: a + 1, ByteEnd: a + len(s) + 1}
}

var phrasePredicates = wordSet("are is was were means contain contains form forms requires require show shows describes described lead leads cause causes")

func cleanTerm(s string, maxWords int) bool {
	ws := words(s)
	if len(ws) < 1 || len(ws) > maxWords || !validWord(ws[0].word) || !validWord(ws[len(ws)-1].word) {
		return false
	}
	for _, w := range ws {
		if phrasePredicates[w.word] {
			return false
		}
	}
	return true
}

// simpleNounSpan admits only a small nominal shape, not arbitrary suffixes
// after a copula. It is not a POS parser.
func simpleNounSpan(s string) bool {
	if !cleanTerm(s, 4) {
		return false
	}
	for i, w := range words(s) {
		if !validWord(w.word) && !(i > 0 && w.word == "of") {
			return false
		}
	}
	return true
}

func sentenceEvidence(path, raw string, line, paragraph, start, end int, kind string) Evidence {
	s, delta := trimmedSpan(raw[start:end])
	a := start + delta
	return Evidence{Path: path, LineStart: line, LineEnd: line, ByteStart: a + 1, ByteEnd: a + len(s) + 1, Paragraph: paragraph, Kind: kind, Excerpt: s}
}

// extractRelations intentionally covers only narrow assertions. Signs of
// attribution, quote, negation, hedge or comma-modified enumeration reject
// a hit rather than silently strengthen the claim. As with Hearst patterns,
// an emitted edge is still a lexical candidate and can be context-dependent.
func extractRelations(path, raw, clean string, line, para int) []Relation {
	if strings.ContainsAny(clean, "\"“”‘’«»>") || strings.Contains(clean, "'") || strings.Contains(clean, ":") || qualified.MatchString(clean) {
		return nil
	}
	out := []Relation{}
	for _, loc := range sentencePattern.FindAllStringIndex(clean, -1) {
		a, b := loc[0], loc[1]
		s, shift := trimmedSpan(clean[a:b])
		a += shift
		if s == "" || len(s) > 200 || !cleanSentence.MatchString(s) {
			continue
		}
		end := len(strings.TrimSuffix(s, "."))
		ev := sentenceEvidence(path, raw, line, para, a, a+len(s), "sentence")
		emit := func(kind, method string, left, right Span) {
			if left.Text != "" && right.Text != "" && termKey(left.Text) != termKey(right.Text) {
				out = append(out, Relation{Kind: kind, Method: method, Subject: left, Object: right, Evidence: ev})
			}
		}
		if m := isaCue.FindStringIndex(s[:end]); m != nil {
			left, right := makeSpan(raw, a, a+m[0]), makeSpan(raw, a+m[1], a+end)
			if simpleNounSpan(left.Text) && simpleNounSpan(right.Text) {
				emit("is-a", "explicit_kind_of", left, right)
			}
			continue
		}
		if m := definitionCue.FindStringIndex(s[:end]); m != nil {
			left, right := makeSpan(raw, a, a+m[0]), makeSpan(raw, a+m[1], a+end)
			if simpleNounSpan(left.Text) && cleanTerm(right.Text, 9) {
				emit("definition", "explicit_means", left, right)
			}
			continue
		}
		if m := exampleCue.FindStringIndex(s[:end]); m != nil {
			parent := makeSpan(raw, a, a+m[0])
			if !simpleNounSpan(parent.Text) {
				continue
			}
			tail := s[m[1]:end]
			fin := predicate.FindStringIndex(tail)
			if fin == nil {
				continue
			}
			list := tail[:fin[0]]
			sep := and.FindAllStringIndex(list, -1)
			if len(sep) > 1 {
				continue
			}
			pieces := []Span{}
			at := a + m[1]
			if len(sep) == 0 {
				pieces = append(pieces, makeSpan(raw, at, at+len(list)))
			} else {
				pieces = append(pieces, makeSpan(raw, at, at+sep[0][0]), makeSpan(raw, at+sep[0][1], at+len(list)))
			}
			valid := true
			for _, p := range pieces {
				valid = valid && simpleNounSpan(p.Text)
			}
			if valid {
				for _, p := range pieces {
					emit("is-a", "such_as", p, parent)
				}
			}
		}
	}
	return out
}

func extractAliases(path, raw, clean string, line, para int) []Alias {
	if qualified.MatchString(clean) || strings.HasPrefix(strings.TrimSpace(clean), ">") {
		return nil
	}
	out := []Alias{}
	ev := func(a, b int) Evidence { return sentenceEvidence(path, raw, line, para, a, b, "alias_passage") }
	for _, m := range explicitAlias.FindAllStringSubmatchIndex(clean, -1) {
		if cleanTerm(clean[m[2]:m[3]], 5) && cleanTerm(clean[m[4]:m[5]], 5) {
			out = append(out, Alias{Term: makeSpan(raw, m[4], m[5]), Alternative: makeSpan(raw, m[2], m[3]), Method: "explicit_alias", Evidence: ev(m[0], m[1])})
		}
	}
	for _, m := range acronym.FindAllStringSubmatchIndex(clean, -1) {
		short := clean[m[2]:m[3]]
		parts := words(clean[:m[0]])
		if len(parts) < len(short) {
			continue
		}
		parts = parts[len(parts)-len(short):]
		if strings.TrimSpace(clean[parts[len(parts)-1].end:m[0]]) != "" {
			continue
		}
		first := parts[0].start
		same := true
		for i, p := range parts {
			if p.word[0] < 'a' || p.word[0] > 'z' || p.word[0]-'a'+'A' != short[i] || i > 0 && strings.TrimSpace(clean[parts[i-1].end:p.start]) != "" {
				same = false
				break
			}
		}
		if !same || !cleanTerm(clean[first:parts[len(parts)-1].end], 8) {
			continue
		}
		out = append(out, Alias{Term: makeSpan(raw, first, parts[len(parts)-1].end), Alternative: makeSpan(raw, m[2], m[3]), Method: "initials_parenthesis", Evidence: ev(first, m[1])})
	}
	return out
}
