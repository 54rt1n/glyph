package ontology

import (
	"fmt"
	"reflect"
)

// CheckReviews preserves decisions across full replacements. A protected ID
// with surviving evidence may not silently disappear (e.g. into a new ID).
func CheckReviews(previous, next Proposal, live map[string]string, review bool) error {
	active := map[string]bool{}
	for _, c := range next.Concepts {
		active[c.ID] = true
	}

	oldCorrections := map[string]Correction{}
	newCorrections := map[string]Correction{}
	protected := map[string]bool{}
	for _, c := range previous.Corrections {
		oldCorrections[c.ID] = c
		protected[c.ID] = true
	}
	for _, c := range next.Corrections {
		newCorrections[c.ID] = c
		old, exists := oldCorrections[c.ID]
		if !exists || !reflect.DeepEqual(old, c) {
			if !review || !active[c.ID] {
				return fmt.Errorf("new or changed correction for %s requires --review and an active concept", c.ID)
			}
		}
	}
	for _, c := range previous.Corrections {
		if _, ok := newCorrections[c.ID]; !ok {
			return fmt.Errorf("correction for %s was omitted; carry it forward", c.ID)
		}
	}

	oldRejections := map[string]RejectedMerge{}
	newRejections := map[string]bool{}
	for _, m := range previous.RejectedMerges {
		oldRejections[mergeKey(m)] = m
		protected[m.A], protected[m.B] = true, true
	}
	for _, m := range next.RejectedMerges {
		key := mergeKey(m)
		newRejections[key] = true
		old, exists := oldRejections[key]
		if exists && old != m {
			return fmt.Errorf("rejected merge %s / %s cannot be rewritten", m.A, m.B)
		}
		if !exists && (!review || !active[m.A] || !active[m.B]) {
			return fmt.Errorf("new rejected merge %s / %s requires --review and two active concepts", m.A, m.B)
		}
	}
	for _, m := range previous.RejectedMerges {
		if !newRejections[mergeKey(m)] {
			return fmt.Errorf("rejected merge %s / %s was omitted; carry it forward", m.A, m.B)
		}
	}
	for _, c := range previous.Concepts {
		if active[c.ID] || !protected[c.ID] {
			continue
		}
		for _, id := range c.Sources {
			if _, ok := live[id]; ok {
				return fmt.Errorf("cannot drop reviewed concept %s while its previous source %s exists", c.ID, id)
			}
		}
	}
	return nil
}
