package articles

import (
	"cmp"
	"slices"
)

// TermRank exposes this bounded occurrence heuristic, not confidence or
// classic C-value. Counts saturate separately at 9. An occurrence is
// nested only if its literal span lies strictly inside another nominated
// span on the same source line. An independent use reduces the discount.
type TermRank struct {
	Base        int `json:"base"`
	Independent int `json:"independent_occurrences_capped"`
	Nested      int `json:"nested_occurrences_capped"`
	Penalty     int `json:"nested_penalty"`
}

func (r TermRank) score() int { return r.Base - r.Penalty }

type rankOccurrence struct {
	key        string
	start, end int
}

func accumulateOccurrences(hits map[string]hit, occurrences []rankOccurrence) {
	slices.SortFunc(occurrences, func(a, b rankOccurrence) int {
		return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(b.end, a.end))
	})
	furthest, lastStart, lastEnd := -1, -1, -1
	for _, o := range occurrences {
		if o.start == lastStart && o.end == lastEnd {
			continue
		}
		h := hits[o.key]
		if o.end <= furthest {
			h.Rank.Nested = min(h.Rank.Nested+1, 9)
		} else {
			h.Rank.Independent = min(h.Rank.Independent+1, 9)
		}
		hits[o.key] = h
		furthest = max(furthest, o.end)
		lastStart, lastEnd = o.start, o.end
	}
}
