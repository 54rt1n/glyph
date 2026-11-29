# Frozen fresh evaluation protocol

Use only these three Class-3 files from the independent research audit. The
annotator read the articles as sources, not extractor output. These cover a
short proposed-measure article, a domain reading index, and a longer retrieval
architecture comparison; they are not a representative sample.

- Recall requires normalized exact surface equality (Unicode case-fold,
  collapsed whitespace). Also report a separate inclusive count for the
  predeclared variants in cases.json; no stemming, substring/synonym
  credit, or new variants. A matching collection row must trace to the
  annotated file, not merely share spelling in another source.
- Compare global displayed candidates at @8, @15 and the full retained
  candidate set (paginate to end); run this both with each file solo and
  with all three files registered, using the same binary-independent
  procedure. Report per-file counts of selected candidates and global
  denominator; “full” is the retained index, not every parser nomination.
  Report local article topic coverage separately if sampled.
- For each top-8 row (per solo file and collection), classify by meaning
  from its supporting source: **useful** if it names a recognizable,
  substantive topic, object/mechanism, measure or distinction in at least
  one cited source; **not useful** if it is a grammatical fragment,
  generic direction/adjective with no named object, bibliographic/editorial
  frame, presentation artifact, or only a duplicate of another row with
  no distinct browsing value; **borderline** when the source supports a
  distinct referent but the pin is too broad or too peripheral to reliably
  orient a reader. Retain all row judgments with short rationales;
  report borderline separately. Do not match against an extractor
  blacklist or treat unannotated terms as false positives by default.
- For qualifier checks, inspect the exact header and cell slices at their
  cited locations. A negative mention may earn topic credit; an asserted
  link reversing its qualification fails. Do not count a skipped link as
  extracted positive evidence.
- Do not change extraction or ranking after inspecting these results.
