package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

// skillText is the agent-facing manual — SKILL.md-shaped so it can be
// dropped into an agent's skill/instructions system verbatim.
const skillText = `---
name: glyph
description: Local graph memory — etch knowledge, link it, retrieve it thinly with progressive disclosure.
---

# Glyph — agent memory skill

Glyph stores project knowledge as a graph of **glyphs** (short-id nodes like g-a1b2).
Memory is **progressive**: bulk commands return one-line **pins**; deepen on purpose.

## Session loop

    glyph context                 # orient: store size, all starred focus, five recent glyphs
    glyph context --verbose       # add type/tag/ref/vector/activity inventory
    glyph context --tag retrieval # standing decisions for one tag (use this before a noisy ask)
    glyph ask "<question>"        # candidates as pins (hybrid BM25 + vectors)
    glyph ask "<question>" --tag retrieval   # same filters as list; pass --tag when you know the topic
    glyph show g-a1b2             # spend budget on ONE node (full body + refs)
    glyph show g-a1b2 --facet neighborhood   # one-hop expand
    glyph related g-a1b2          # depth-1 graph around the root (both directions)
    glyph related g-a1b2 --depth 3 --direction out  # follow what flowed from it

## Writing (same energy as daily notes — timestamps are automatic)

    glyph etch --type note --summary "Experiment: Y failed" "Tried X; Y failed because Z"
    glyph etch --star --type decision --tag retrieval --summary "Retrieval: choose A" --ref url:https://… "We chose A over B"
    glyph etch --json --summary "Scanning label" "…"   # ack includes id, summary, and resolved line
    glyph link g-a1b2 g-c3d4 --as supports
    glyph link g-dec g-a g-b g-c --as supports   # one src, many dests

**Knowledge changed? Amend, don't re-etch a near-duplicate:**

    glyph amend g-a1b2 "Updated conclusion"
    glyph amend g-a1b2 --summary "Updated scanning label"
    glyph amend g-a1b2 --star      # idempotently add to active focus
    glyph amend g-a1b2 --unstar    # idempotently remove from active focus
    glyph amend g-a1b2 --append "COMPLETE: shipped"   # keep the start note; history in one glyph
    glyph amend g-a1b2 --tag +packing --tag -draft --ref +path:internal/store/store.go

**Mid-refactor batch (etch + link in one file):**

    glyph etch --graph graph.json
    # graph.json:
    # {
    #   "etch": [
    #     {"id": "dec", "summary": "Runtime: three-PR split", "starred": true, "type": "decision", "tags": ["runtime"], "body": "Split into 3 PRs"},
    #     {"id": "n1", "type": "note", "body": "PR1: extract estimator"}
    #   ],
    #   "link": [{"src": "dec", "dst": "n1", "as": "supports"}]
    # }
    # "id" values are aliases remapped to real g-xxxx; links may also name existing glyphs.

## Reading with filters (time is a query, never a write flag)

    glyph list --type note --today
    glyph list --star
    glyph list --since 2026-07-01 --tag retrieval
    glyph ask "what did we decide about retrieval?" --limit 8
    glyph ask "open questions" --type decision --today   # ask takes the same filters as list

## The three relations — do not collapse them

- **Tags** classify: what kind/topic is this? (--tag retrieval)
- **Refs** cite: loose reference to anything outside the graph (--ref url:… , path:… , bead:… , uuid:…)
- **Links** connect two glyphs with a typed edge (glyph link A B --as supports)

Never put a URL in a tag. Never ref another glyph — link it.

## Facet ladder (disclosure levels, cheapest first)

    id → pin → card → body → neighborhood

Defaults: list/ask/related return **pin**; show returns **body**. Use --facet to override.
Pins use an explicit one-line summary when present and otherwise fall back to the first body line.
When output says "showing N of M", the window is full — memory is not empty.
Budgets are counted in **words** (not tokens; ~4 words ≈ 3 tokens). Context is unlimited by default so every starred glyph remains visible; set --budget explicitly to cap it.

## Retrieval quality

ask always works: BM25 keyword search is the floor. If an embedding model is
configured (glyph model), semantic matches blend in — same command, better ranking.
No model, no problem: results are keyword + tag matches only.

## Ontology

    glyph ontology              # browse authored topics and links
    glyph ontology --tag TOPIC  # focus, then glyph show ID for evidence

## Rules of thumb

- Etch freely and briefly; one idea per glyph.
- Give durable or long-bodied glyphs a scanning summary; star only the current focus set.
- Traverse from a root with related --depth N; use --direction out for consequences and both for full context.
- Deepen intentionally: one show at a time, not full bodies in bulk.
- Amend stale knowledge; forget wrong knowledge (glyph forget g-x).
- Know the tag? glyph context --tag X before a wide ask.
- Add --json for machine-readable output (or GLYPH_FORMAT=json). etch --json returns id, type, tags, first line.
`

var skillCmd = &cobra.Command{
	Use:   "skill",
	Short: "Print the agent usage skill (teaches progressive disclosure)",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		if jsonOut() {
			return emitJSON(map[string]string{"skill": skillText})
		}
		fmt.Print(skillText)
		return nil
	},
}
