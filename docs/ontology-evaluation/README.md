# Frozen ontology-learning check

`cases.txt`, `expectations.md`, the three `heldout-*.md` fixtures,
and the research digests were frozen before extractor edits. Keep their
checksums intact across algorithm versions. The six development articles
were selected in the prior independent trial; the two other research
articles and the three controlled fixtures are held-out. The source research
documents reside in the Brainstormer workspace, not in Glyph.

Run with Python 3 against any compatible CLI binary from the article feature
onward (evaluation only; no Python dependency for Glyph):

    python3 evaluate.py <glyph-binary> <workspace>/docs/research <output-dir> --split development
    python3 evaluate.py <glyph-binary> <workspace>/docs/research <output-dir> --split heldout

The script verifies the freeze, uses disposable registrations, holds all
disclosure budgets at 8, and writes ASCII reports plus JSON evidence.
Recall is exact normalized spelling in the displayed labels. Annotated
relation correctness is narrow: exact direction, endpoint surface strings,
kind and source line, plus independently checked byte slices. The
combined development precision spot check and false-merge review are
human readings of those artifacts, not an exhaustive semantic score.

**Locator erratum:** the frozen `agenda` annotation points to line 180 of
`collective-choice-and-rules.md`; the literal word is on line 179. The
validator failed before any held-out result was written. The evaluator
corrects only this locator; the frozen term, budget, corpus, split and
original annotation bytes remain unchanged.
