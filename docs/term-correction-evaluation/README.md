# Bounded term correction evaluation

The cases, source digests and semantic review rubric were frozen before
any baseline or revised output was inspected. Run the same command against
both binaries; neither the old 24 learning annotations nor the related
research diagnostic cases are reclassified as fresh.

    python3 evaluate.py <glyph> <workspace>/docs/research <output-dir>

The driver verifies frozen annotations and source bytes, compares real
@8/@15 pages to full retained ranks, verifies cited passage byte spans,
and records exact and predeclared-variant scores for solo and collection
registration. Classification of every top-8 row is separately recorded in
TOP8_REVIEW.md. Only the frozen expected column is scored; the report
separately describes an annotation that pointed at the wrong column.
