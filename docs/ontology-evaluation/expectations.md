# Frozen competency cases

Freeze before modifying the extractor. The existing implementation is not an
annotation source. These are small engineering cases, not a universal gold set.

1. Which annotated domain terms can a reader find in the first 8 candidates
   when registering each source alone? Use exact normalized label equality
   (case/whitespace only; do not award substring or stemming matches). The
   cited source lines for the human annotations are in cases.txt. Ask the
   same question for salient topic membership in the first 8 article labels.
   Two unseen-by-the-generator article choices are designated held-out;
   do not compare revised outputs for those until implementation is frozen.
2. What is a subtype or definition asserted in the held-out short prose
   files? Expect these links with source line (subject -> object):
   - heldout-relations.md:3 wax seal --is-a--> tamper indicator
   - heldout-relations.md:4 bolt seals --is-a--> container seals
   - heldout-relations.md:4 cable seals --is-a--> container seals
   - heldout-relations.md:5 warning card --definition--> printed record of a safety concern
   - heldout-relations.md:11 lock --is-a--> closure device
   - heldout-context-a.md:3 bank --is-a--> landform
   - heldout-context-b.md:3 bank --is-a--> financial institution
   Lines 6–10 of heldout-relations are negatives (negation, hedge, quote,
   ambiguous modified enumeration, plain copula). Match relation type,
   normalized endpoint text and evidence line. Assess only emitted rows
   from these three fixtures (8-row budget per group or endpoint query).
3. Can the reader navigate exact evidence without equating different uses?
   Held-out banks on line 3 of each context file are separately grounded;
   COS in context-a line 6 expands only to Coastal observation station;
   in context-b line 6 it expands only to Customer onboarding service.
   Do not link the two expansions. Related or contrastive vocabulary on
   lines 7–8 of context-b does not establish alias identity. Count four
   negative equivalence cases: bank contexts, COS expansions, access/denial,
   demand/supply. Grouping for navigation alone isn't equivalence.
4. Precision spot check on combined six development files: judge all top
   8 candidate rows and first 8 topic rows (or fewer if unavailable).
   Editorial/procedural phrases, generic predicates/verbs and whole
   document titles are not useful domain terms; keep a row-by-row record.
   Inspect one causal term drilldown and the labeled relation fixtures
   for exact byte spans, not just output shape.

The synthetic held-out passages are controlled positives/negatives, not
claims about the six research documents. Thresholds and parser decisions
must be based on independent development fixtures or the six known sources.
