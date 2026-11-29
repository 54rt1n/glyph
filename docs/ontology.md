# Browse authored topics and optional ontology indexes

With authored glyphs, `glyph ontology` lists their authored tags by glyph
count, then shows two summaries for each of the first four topics on the
directory page. A topic is a tag, not an inferred concept or taxonomy.
`glyph ontology --tag TAG` lists glyphs of every type under one exact raw
tag, starred first and then in ID order. `--untagged` is a separate view.
The directory hides batch-code and status tags by presentation only;
`--all-tags` reveals them, and `--tag` addresses a hidden tag directly.

`--limit`/ `--offset` page tag names in the directory or glyphs in the focus,
never the nested previews. `--connections` (default 2, range 0–50) separately
bounds authored links touching displayed glyphs. Links with both endpoints
displayed come first; all preserve the stored direction and label.
`glyph ontology show g-…` gives the source summary and link cards;
`glyph show g-…` opens the full body, and `glyph related g-…` explores links.
These authored views query one read snapshot. They don't compile the
derived index or require an article index or model.

## Optional derived and imported concepts

Use `glyph ontology --view concepts` or a concept query with
`glyph ontology show` to see the existing index. It builds lazily, refreshes
after source or compiler changes, and otherwise reuses the cache. Without
authored glyphs the default can still display the article report.

The conservative compiler takes the title from a glyph marked `--type concept`
(with a summary or leading `#` title), or from a leading `Concept: Name` or
`# Concept: Name` declaration in any glyph. It quotes the first body
paragraph (up to 400 characters) as a **source excerpt**, not a generated
definition. Existing links between extracted glyphs keep their labels and
direction as **authored glyph links**, not inferred entailments. Tag groups
count tagged glyphs separately. Similar wording is not a merge, and the
compiler does not infer aliases, training-free semantic clusters, definitions
or hierarchy from co-occurrence. A store without explicit concept material
can honestly report zero concepts.

For example:

```sh
glyph etch --type concept --summary "Retrieval pin" "A short preview of an authored glyph."
glyph ontology --view concepts
glyph ontology show "Retrieval pin"
```

Optional curated imports can add evidence-backed definitions, aliases and
semantic relations through an agent's local and cross-source reading.
Glyph validates structure, freshness and references, not whether a claim is
true. This optional workflow draws on [NVIDIA's local and cross-source
compilation stages](https://github.com/NVIDIA/auto-ontology/blob/main/docs/architecture.md).

## Discover topics in local articles

```sh
glyph ontology sources add notes/one.md notes/two.txt
glyph ontology sources list
glyph ontology --view concepts           # article candidates and shared wording
glyph ontology articles                  # local salient topics, plus shared wording
glyph ontology show <a-candidate-id>      # lexical group, scoped mentions, and evidence
glyph ontology show <m-mention-id>        # one article context and explicit aliases
glyph ontology show <t-topic-id>          # member-article passages
glyph ontology sources remove notes/one.md
```

Only explicit files inside the workspace are eligible; command paths are
relative to the invocation directory, whereas saved paths are relative to
the workspace. No directory traversal, hyperlink dereference, or URL
access is performed. Symbolic links are rejected, even in-root links.
Registration neither reads article contents nor edits files or model
settings. Unregistering a path never deletes its file. File errors are
reported; unread inputs do not contribute candidates or coverage.

Article discovery accepts up to 32 UTF-8 .md/.txt files, 1 MiB each.
It scores short noun-shaped spans and meaningful single words with frequency,
heading/lead salience, short term cells, definition cues and cross-document
specificity. These are English-oriented heuristics, not a POS tagger. A
wording match groups source-local mentions for browsing, not as a single
proven sense. Explicitly named aliases and initials are scoped to the article
where they occur; conflicting expansions remain choices. Evidence uses a
workspace path, line range, paragraph ordinal and one-based byte columns
(exclusive end); JSON retains the exact excerpt.

Some broad nouns are eligible inside compounds but not as bare statistical
unigrams. A small local rank discount reflects whether exact spans occur
inside longer nominated terms or independently. JSON term drilldown exposes
the base score, capped counts and discount under ranking; these are
heuristics, not confidence. A simple Markdown pipe table with a delimiter
can also be shown in drilldown as a *qualified source row*, pairing cells
with exact column headers and locators. It is not a claim, and the parser
never promotes a negative qualifier into a positive relation.

Each article can have its own salient topics without any supporting second
document. Cross-article shared wording, lexical token overlap and optional
cosine similarity from the existing **local** configured model are separate
associations; they do not invent aliases, disjointness, semantic identity or
entailments. The report also shows **uncertified** relation candidates from a
small set of same-line explicit patterns (kind/type/subtype-of, means, and
simple such-as). It keeps the source sentence, both spans and the pattern;
negated, hedged, quoted or ambiguous cases are mostly left unresolved.
Authored and imported semantics remain separate.

See [the frozen evaluation cases](ontology-evaluation/expectations.md) for
questions, scope and weaknesses. Patterns are inspired by
[Hearst](https://aclanthology.org/C92-2082.pdf), not implemented as a general
constituent parser.

Warm reports hash registered file contents but reuse extraction.
Changed files alone are re-extracted, while shared rankings can be rebuilt.
The short SQLite publication validates the registry and observed inputs;
local files are not locked. Article discovery is bounded/heuristic, not a
full Markdown parser, named-entity recognizer, or semantic reasoner.

## Working commands

- `glyph ontology`: authored tag directory by default. Use `--view concepts` for
  stored concepts, typed connections, ambiguous names, and freshness.
- `glyph ontology show <id|name|alias>`: exact name or alias after case and whitespace
  normalization (matching ID wins). An ambiguous term lists choices.
  `glyph show <glyph-id>` retrieves its authored text; `glyph related <glyph-id>`
  shows authored labels and direction rather than compiled concept relations.
- In the concept view, `--limit` (1–50, default 8) and `--offset` page each
  top-level section independently. `More:` retains the view and window size.
- `glyph ontology inventory --body --limit 10` returns JSON containing source
  glyph IDs, hashes, text, metadata, tags, refs, and incident authored links.
  Without `--body` the text body is omitted. Follow `next_after` with
  `--after ID`; the corpus token and revision must be identical across pages.
- `glyph ontology export` returns the prior imported version-1 proposal (or blank
  template), with its own base revision. It does not export the regenerable local cache. A published export preserves its
  previous corpus token and evidence fingerprints even when stale.
- `glyph ontology validate draft.json` checks a full replacement and does not
  publish it. `glyph ontology apply draft.json` publishes the full imported layer; both
  also accept `-` for stdin. Re-inventory and reconcile on conflicts, not just
  updating a token. Exact replay is unchanged while its inputs are current.
- Reports and acknowledgments support `--json` or `GLYPH_FORMAT=json`.
  Inventory and export always use JSON. Ontology errors exit 1; in JSON
  mode stdout contains one object with `status: "error"` and an `error` with
  a stable `code` and a diagnostic `message`. Missing, stale, and ambiguous
  inspections exit 0.

## Optional import example: separating two meanings

In a disposable initialized store, create two authored glyphs:

```sh
glyph etch --summary "Retrieval pin" "A retrieval pin is a one-line preview of a stored glyph."
glyph etch --summary "Map pin" "A map pin marks a location on a map."
glyph ontology inventory --body --limit 1 > first.json
# Read next_after from first.json (if present), then:
glyph ontology inventory --body --limit 1 --after <next_after> > second.json
glyph ontology export > draft.json
```

The two local extractions support separate scopes (retrieval and cartography)
and share a useful lookup alias, `pin`. The cross-source pass keeps two distinct
IDs, not an alias-driven merge. It does not need a concept relationship just
because the label is shared. In the exported draft, use the real corpus token
and the two real source stamps; put the following in its `concepts` array
(substitute the actual glyph IDs):

```json
[
  {"id":"c-retrieval-pin","name":"Retrieval pin","scope":"Glyph retrieval",
   "definition":"A one-line preview of a stored glyph.","aliases":["pin"],
   "provenance":"asserted","sources":["g-replace-retrieval-id"]},
  {"id":"c-map-pin","name":"Map pin","scope":"Cartography",
   "definition":"A marker for a location on a map.","aliases":["pin"],
   "provenance":"asserted","sources":["g-replace-map-id"]}
]
```

Run `glyph ontology validate draft.json`, `glyph ontology apply draft.json`,
and `glyph ontology show pin`. The two glyphs above are authored inputs; the
two concept entries are the derived interpretation. A separate demonstration
on a real workspace backup and its evidence assessment are recorded in the
implementation handoff; automated tests use disposable fixtures.

## Import contract v1 and cache boundaries

- The top-level contract is `version`, `base_revision`, `corpus`, `sources`,
  `concepts`, `relations`, `corrections`, and `rejected_merges`. All five
  collections are arrays, even when empty. The proposal size limit is 16 MiB.
- `sources` is the subset actually examined. Add a stamp even if no concept
  came from it. Coverage counts current examined inputs, not mapped sources,
  truth, model confidence, or answerability. A corpus token covers *all*
  inventory inputs, including unexamined glyphs.
- Concepts use stable caller-chosen `c-` IDs, a name, scope, single-line
  definition, aliases, and evidence. Relations have directed `from` and `to`
  IDs and `kind`: `is-a`, `part-of`, `depends-on`, `contrasts-with`, or
  `related-to`. Do not manufacture a hierarchy. Evidence consists of
  `provenance` (`asserted` or `inferred`), `sources` (glyph IDs), and optional
  `authored_links` (IDs shown in inventory). Both endpoint glyphs must be
  cited for any linked evidence. Direction and labels remain authored facts;
  the semantic applicability of a concept relation is the caller's judgment.
- `corrections` overlay wording (same concept ID, complete name/scope/
  definition/aliases, and reason). `rejected_merges` have two distinct IDs
  (`a`, `b`) and a reason. The flag `--review` lets a caller explicitly
  assert a new review or change reviewed wording; it is not access control
  or independent fact-checking. Carry those records forward. V1 does not
  revoke a review or let a refresh discard a protected concept while any of
  its previous source glyphs still exists. A protected concept with all
  prior sources gone may retire; its review records persist in export.
- Source fingerprints cover summary, body, type, metadata, ordered tags,
  refs, and incident links (both endpoints). Focus, timestamps, and
  embeddings are not extraction inputs. Reports keep imported claims and flag changed and deleted
  supports but cannot retrieve old glyph versions. Stale output reflects
  the last compilation, not a revalidation of its conclusions.
- Imported concepts take precedence over local entries from any glyph they
  cite and over local entries with reserved IDs. No automatic merge is
  performed, and automatic refresh never changes imported claims, aliases,
  relations, wording corrections, or rejected merges. The report marks
  stale imports separately; live local output does not revalidate them.
- SQLite stores a whole regenerable cache and a separate imported snapshot.
  Warm reads parse and sort the cached data but avoid reading or hashing
  all bodies. A source-change clock and compiler version trigger refresh;
  a SQLite write transaction serializes cold builds and publication.
  Inventory, apply, and cold or changed-cache builds check the corpus.
  Reverting to identical source content reuses the local index. If
  generation or publication fails, the report errors instead of calling
  stale data current. Pagination bounds disclosure, not computation.
