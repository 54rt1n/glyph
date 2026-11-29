package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/54rt1n/glyph/internal/articles"
	"github.com/54rt1n/glyph/internal/config"
	"github.com/54rt1n/glyph/internal/ontology"
	"github.com/54rt1n/glyph/internal/store"
	"github.com/spf13/cobra"
)

func newOntologyCommand() *cobra.Command {
	const maxLimit = 50
	var limit, offset, connections int
	var view, tag string
	var allTags, untagged bool
	run := func(cmd *cobra.Command, args []string) error {
		if limit < 1 || limit > maxLimit || offset < 0 {
			return fmt.Errorf("%w: use --limit 1..%d and a nonnegative --offset", errOntologyArg, maxLimit)
		}
		term := ""
		if len(args) == 1 {
			term = strings.TrimSpace(args[0])
			if term == "" {
				return fmt.Errorf("%w: concept name or ID cannot be empty; inspect glyph ontology", errOntologyArg)
			}
		}
		if connections < 0 || connections > maxLimit {
			return fmt.Errorf("%w: use --connections 0..%d", errOntologyArg, maxLimit)
		}
		tagSet := term == "" && cmd.Flags().Changed("tag")
		if term == "" {
			if view != "topics" && view != "concepts" {
				return fmt.Errorf("%w: use --view topics or concepts", errOntologyArg)
			}
			if (tagSet && untagged) || view == "concepts" && (tagSet || untagged || allTags) {
				return fmt.Errorf("%w: choose one of an authored tag, --untagged, or --view concepts", errOntologyArg)
			}
		}
		proj, st, err := openStore()
		if err != nil {
			return ontologyOperationError(err)
		}
		defer st.Close()
		if (term == "" && view == "topics") || strings.HasPrefix(term, "g-") {
			q := store.TopicQuery{Tag: tag, TagSet: tagSet, Untagged: untagged, AllTags: allTags, Offset: offset,
				Limit: limit, Connections: connections, GlyphID: term}
			t, err := st.AuthoredTopics(cmd.Context(), filepath.Base(proj.Root), q)
			if err != nil {
				return ontologyOperationError(err)
			}
			if (term == "" && (t.GlyphCount > 0 || tagSet || untagged || allTags)) || (term != "" && t.EntryCount > 0) {
				if term != "" && offset != 0 {
					return fmt.Errorf("%w: a glyph detail is not paged; use glyph related %s to explore links", errOntologyArg, term)
				}
				if jsonOut() {
					return writeOntologyJSON(cmd, t)
				}
				printAuthoredTopics(cmd.OutOrStdout(), t)
				return nil
			}
		}
		r, err := st.EnsureOntologyReport(cmd.Context(), term, offset, limit)
		if err != nil {
			return ontologyOperationError(err)
		}
		index, articleRev, err := st.EnsureArticles(cmd.Context(), proj)
		if err != nil {
			return articleError(err)
		}
		if r.Status == "not_found" {
			ar := index.Report(articleRev, "show", term, offset, limit)
			if ar.Status == "not_found" {
				return fmt.Errorf("%w: no concept matching %q; inspect glyph ontology", errUnknownConcept, term)
			}
			if jsonOut() {
				return writeOntologyJSON(cmd, ar)
			}
			printArticleReport(cmd.OutOrStdout(), ar, true)
			return nil
		}
		var supplement *articles.Report
		if term == "" && index != nil {
			a := index.Report(articleRev, "overview", "", offset, limit)
			supplement = &a
			if r.Status == "empty" {
				r.Status = "overview"
			}
		}
		if jsonOut() {
			if supplement != nil {
				return writeOntologyJSON(cmd, struct {
					ontology.Report
					ArticleOntology *articles.Report `json:"article_ontology"`
				}{r, supplement})
			}
			return writeOntologyJSON(cmd, r)
		}
		if supplement != nil {
			fmt.Fprintln(cmd.OutOrStdout(), "o--o  ARTICLE ONTOLOGY")
			printArticleReport(cmd.OutOrStdout(), *supplement, false)
			if r.Concepts.Total > 0 || r.ImportedRevision > 0 || r.Coverage.Current > 0 {
				fmt.Fprintln(cmd.OutOrStdout())
				printOntology(cmd.OutOrStdout(), r)
			}
			if r.NextOffset == nil && supplement.NextOffset != nil {
				fmt.Fprintf(cmd.OutOrStdout(), "More: glyph ontology --view concepts --limit %d --offset %d\n", limit, *supplement.NextOffset)
			}
		} else {
			printOntology(cmd.OutOrStdout(), r)
		}
		return nil
	}
	root := &cobra.Command{
		Use: "ontology", Short: "Browse authored topics, or use --view concepts for the derived index", Args: ontologyArgs(cobra.NoArgs), RunE: run,
	}
	root.PersistentFlags().IntVar(&limit, "limit", 8, "topic names or focused glyphs per page (1–50); per section in concept view")
	root.PersistentFlags().IntVar(&offset, "offset", 0, "skip topic names or focused glyphs; per section in concept view")
	root.Flags().StringVar(&view, "view", "topics", "topics (authored tags) or concepts (derived/imported index)")
	root.Flags().StringVar(&tag, "tag", "", "show all glyph types in this exact authored tag")
	root.Flags().BoolVar(&untagged, "untagged", false, "browse glyphs with no authored tags")
	root.Flags().BoolVar(&allTags, "all-tags", false, "show batch and status tags in the directory")
	root.Flags().IntVar(&connections, "connections", defaultConnections, "maximum authored connection cards (0–50)")
	show := &cobra.Command{
		Use: "show <id|name|alias>", Short: "Inspect an authored glyph or a concept with its evidence", Args: ontologyArgs(cobra.ExactArgs(1)), RunE: run,
	}
	show.Flags().IntVar(&connections, "connections", defaultConnections, "maximum connection cards for an authored glyph (0–50)")
	root.AddCommand(show)
	root.AddCommand(articleSourcesCommand(), articleClassificationsCommand(&limit, &offset, maxLimit))
	var after string
	var bodies bool
	inventory := &cobra.Command{
		Use: "inventory", Short: "Export a deterministic page of extraction inputs (JSON)", Args: ontologyArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if limit < 1 || limit > maxLimit || offset != 0 {
				return fmt.Errorf("%w: inventory uses --limit 1..%d and --after rather than --offset", errOntologyArg, maxLimit)
			}
			_, st, err := openStore()
			if err != nil {
				return ontologyOperationError(err)
			}
			defer st.Close()
			inv, err := st.OntologyInventory(cmd.Context(), after, limit, bodies)
			if err != nil {
				return ontologyOperationError(err)
			}
			return writeOntologyJSON(cmd, inv)
		},
	}
	inventory.Flags().StringVar(&after, "after", "", "begin after this glyph ID (inventory next_after)")
	inventory.Flags().BoolVar(&bodies, "body", false, "include complete glyph bodies in the page")
	root.AddCommand(inventory, &cobra.Command{
		Use: "export", Short: "Export the optional imported snapshot or an empty v1 template (JSON)", Args: ontologyArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, st, err := openStore()
			if err != nil {
				return ontologyOperationError(err)
			}
			defer st.Close()
			proposal, err := st.ExportOntology(cmd.Context())
			if err != nil {
				return ontologyOperationError(err)
			}
			// Compact output round-trips under the proposal size bound.
			return json.NewEncoder(cmd.OutOrStdout()).Encode(proposal)
		},
	})
	for _, validate := range []bool{true, false} {
		name, description := "apply", "Validate and replace the optional imported snapshot (not a patch)"
		if validate {
			name, description = "validate", "Check an import proposal without applying or compiling"
		}
		var review bool
		cmd := &cobra.Command{
			Use: name + " <file|->", Short: description, Args: ontologyArgs(cobra.ExactArgs(1)),
			RunE: func(cmd *cobra.Command, args []string) error {
				var in io.Reader = cmd.InOrStdin()
				if args[0] != "-" {
					f, err := os.Open(args[0])
					if err != nil {
						return ontologyOperationError(err)
					}
					defer f.Close()
					in = f
				}
				_, st, err := openStore()
				if err != nil {
					return ontologyOperationError(err)
				}
				defer st.Close()
				result, err := st.ApplyOntology(cmd.Context(), in, review, validate)
				if err != nil {
					return ontologyOperationError(err)
				}
				if jsonOut() {
					return writeOntologyJSON(cmd, result)
				}
				if validate {
					fmt.Fprintf(cmd.OutOrStdout(), "ontology: %s | base revision %d | %d concepts, %d relations\nNo changes applied\n",
						result.Status, result.BaseRevision, result.ConceptCount, result.RelationCount)
				} else {
					fmt.Fprintf(cmd.OutOrStdout(), "ontology: %s | revision %d | %d concepts, %d relations\nView: glyph ontology\n",
						result.Status, result.Revision, result.ConceptCount, result.RelationCount)
				}
				return nil
			},
		}
		cmd.Flags().BoolVar(&review, "review", false, "allow explicitly reviewed corrections or rejected merges")
		root.AddCommand(cmd)
	}
	return root
}

func writeOntologyJSON(cmd *cobra.Command, v any) error {
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func printOntology(w io.Writer, r ontology.Report) {
	if r.Status == "not_generated" {
		fmt.Fprintf(w, "o--o  ONTOLOGY | not generated\n%d source glyphs\nStart: glyph ontology inventory --body\nWorkflow: glyph skill\n", r.Coverage.Current)
		return
	}
	if r.Freshness == "stale" {
		fmt.Fprintln(w, "WARNING: ontology sources changed; report reflects the last compilation.")
	}
	if r.ImportedFreshness == "stale" {
		fmt.Fprintln(w, "WARNING: imported evidence changed; imported claims are retained, not revalidated.")
	}
	var next, read, query string
	more := "glyph ontology"
	switch r.Status {
	case "ambiguous":
		fmt.Fprintf(w, "AMBIGUOUS: %s\n", ontology.Clip(r.Query, 85))
		printPins(w, "Choices", r.Concepts, r.Offset)
		if len(r.Concepts.Items) > 0 {
			next = "glyph ontology show " + r.Concepts.Items[0].ID
		}
		more += " show"
		query = " -- " + shellQuote(ontology.Key(r.Query))
	case "concept":
		d := r.Detail
		label := d.Provenance
		if d.Origin == ontology.LocalAuthoredConcept {
			label = "authored concept"
		}
		head := fmt.Sprintf("%s  %s [%s]", ontology.SafeText(d.Name), d.ID, label)
		if ontology.Width(head) <= 100 {
			fmt.Fprintln(w, head)
		} else {
			fullLine(w, "", d.Name, "  ")
			fmt.Fprintf(w, "  %s [%s]\n", d.ID, label)
		}
		description := d.Definition
		if d.Origin == ontology.LocalAuthoredConcept {
			description = "Source excerpt: " + d.SourceExcerpt
			if d.SourceExcerpt == "" {
				description = "No description in source."
			}
		}
		for _, line := range ontology.Wrap(description, 94) {
			fmt.Fprintln(w, "  "+line)
		}
		fullLine(w, "  Scope: ", d.Scope, "    ")
		if len(d.Aliases) > 0 {
			fullLine(w, "  Aliases: ", strings.Join(d.Aliases, ", "), "    ")
		}
		printSection(w, "CONNECTIONS", d.Relations.Total, len(d.Relations.Items), r.Offset)
		for _, rel := range d.Relations.Items {
			kind := ontology.SafeText(rel.Kind)
			label := relationLabel(rel.RelationPin)
			dir, arrow := "OUT", "--"+kind+"-->"
			if rel.To == d.ID {
				dir, arrow = "IN ", "<--"+kind+"--"
			}
			prefix := fmt.Sprintf("  %s %s %s", dir, arrow, rel.Other.ID)
			suffix := " [" + label + "]"
			extra := ontology.SafeText(rel.Other.Name)
			if ontology.Width(prefix+" "+extra+suffix) <= 100 {
				fmt.Fprintln(w, prefix+" "+extra+suffix)
			} else {
				if ontology.Width(prefix+suffix) <= 100 {
					fmt.Fprintln(w, prefix+suffix)
				} else {
					fmt.Fprintf(w, "  %s %s%s\n", dir, rel.Other.ID, suffix)
					fullLine(w, "    Relationship: ", kind, "      ")
				}
				fullLine(w, "    ", extra, "    ")
			}
			for _, s := range rel.Sources.Items {
				fmt.Fprintf(w, "    evidence: %s [%s]\n", ontology.SafeText(s.ID), s.Status)
			}
			if len(rel.Sources.Items) < rel.Sources.Total {
				nextEvidence := "see glyph ontology export"
				if rel.Origin == ontology.LocalAuthoredLink {
					nextEvidence = "use --limit 2 to see both endpoints"
				}
				fmt.Fprintf(w, "    evidence: 1-%d of %d; %s\n", len(rel.Sources.Items), rel.Sources.Total, nextEvidence)
			}
			printNestedLinks(w, rel.AuthoredLinks)
		}
		printSection(w, "SOURCES", d.Sources.Total, len(d.Sources.Items), r.Offset)
		for _, s := range d.Sources.Items {
			prefix := fmt.Sprintf("  %s [%s]", ontology.SafeText(s.ID), s.Status)
			title := s.CurrentSummary
			if title != "" && s.Status == "changed" {
				title = "current summary: " + title
			}
			fullLine(w, prefix+"  ", title, "    ")
			if read == "" && s.Status != "deleted" {
				read = "glyph show " + shellQuote(s.ID)
			}
		}
		if d.AuthoredLinks.Total > 0 {
			printSection(w, "AUTHORED LINKS", d.AuthoredLinks.Total, len(d.AuthoredLinks.Items), r.Offset)
			for _, id := range d.AuthoredLinks.Items {
				fmt.Fprintf(w, "  %s\n", ontology.SafeText(id))
			}
		}
		printAmbiguities(w, d.Ambiguities, r.Offset)
		if d.CorrectionReason != "" {
			fmt.Fprintf(w, "\nREVIEWED WORDING (source reading: %s)\n", d.SourceProvenance)
			for _, reason := range ontology.Wrap(d.CorrectionReason, 94) {
				fmt.Fprintln(w, "  "+reason)
			}
		}
		printSection(w, "REJECTED MERGES", d.RejectedMerges.Total, len(d.RejectedMerges.Items), r.Offset)
		for _, m := range d.RejectedMerges.Items {
			fmt.Fprintf(w, "  %s != %s\n", m.A, m.B)
			for _, line := range ontology.Wrap(m.Reason, 92) {
				fmt.Fprintln(w, "    "+line)
			}
		}
		more += " show " + d.ID
	default:
		more += " --view concepts"
		fmt.Fprintln(w, "o--o  ONTOLOGY")
		if r.Status == "empty" {
			fmt.Fprintln(w, "\nNo concepts extracted")
			if r.CompilerVersion != 0 && r.Coverage.Current > 0 {
				fmt.Fprintln(w, "Local extraction uses concept glyphs or leading Concept: declarations.")
			}
		}
		printPins(w, "CONCEPTS", r.Concepts, r.Offset)
		printSection(w, "CONNECTIONS", r.Relations.Total, len(r.Relations.Items), r.Offset)
		for _, rel := range r.Relations.Items {
			head := fmt.Sprintf("  %s --%s--> %s [%s]", rel.From, ontology.Clip(rel.Kind, 28), rel.To, relationLabel(rel))
			if room := 95 - len(head); room >= 20 {
				a, b := ontology.Clip(rel.FromName, (room-3)/2), ontology.Clip(rel.ToName, (room-3)/2)
				head += fmt.Sprintf(" (%s > %s)", a, b)
			}
			fmt.Fprintln(w, head)
		}
		printAmbiguities(w, r.Ambiguities, r.Offset)
		if r.TagGroups != nil && r.TagGroups.Total > 0 {
			printSection(w, "TAG GROUPS (not concepts)", r.TagGroups.Total, len(r.TagGroups.Items), r.Offset)
			for _, g := range r.TagGroups.Items {
				fmt.Fprintf(w, "  %s  %d tagged\n", ontology.Clip(g.Tag, 70), g.SourceCount)
			}
		}
		if len(r.Concepts.Items) > 0 {
			next = "glyph ontology show " + r.Concepts.Items[0].ID
		}
	}
	c := r.Coverage
	if r.CompilerVersion > 0 {
		fmt.Fprintf(w, "\nlocal rev %d | %s | %d/%d sources processed | compiler %d\n", r.Revision, r.Freshness, c.Indexed, c.Current, r.CompilerVersion)
	} else {
		fmt.Fprintf(w, "\nrev %d | %s | %d/%d sources processed | %d unprocessed, %d changed, %d deleted\n",
			r.Revision, r.Freshness, c.Indexed, c.Current, c.Unprocessed, c.Changed, c.Deleted)
	}
	if imp := r.ImportedCoverage; imp != nil {
		fmt.Fprintf(w, "import rev %d | %s | %d/%d current processed | %d unprocessed, %d changed, %d deleted\n",
			r.ImportedRevision, r.ImportedFreshness, imp.Indexed, imp.Current, imp.Unprocessed, imp.Changed, imp.Deleted)
	}
	if r.CorrectionCount > 0 || r.RejectedMergeCount > 0 {
		fmt.Fprintf(w, "%d corrections | %d rejected merges\n", r.CorrectionCount, r.RejectedMergeCount)
	}
	if r.Freshness == "stale" {
		fmt.Fprintln(w, "Refresh workflow: glyph skill")
	}
	if next != "" {
		fmt.Fprintln(w, "Next: "+next)
	}
	if read != "" {
		fmt.Fprintln(w, "Read: "+read)
	}
	if r.NextOffset != nil {
		if r.Limit != 8 {
			more += fmt.Sprintf(" --limit %d", r.Limit)
		}
		fmt.Fprintf(w, "More: %s --offset %d%s\n", more, *r.NextOffset, query)
	}
}

func printPins(w io.Writer, title string, p ontology.Page[ontology.ConceptPin], offset int) {
	printSection(w, title, p.Total, len(p.Items), offset)
	for _, c := range p.Items {
		suffix := fmt.Sprintf("  %d mapped sources", c.SourceCount)
		if c.SourceCount == 1 {
			suffix = "  1 mapped source"
		}
		switch c.Origin {
		case ontology.LocalAuthoredConcept:
			suffix += " [authored]"
		case ontology.ImportedSemantic:
			suffix += " [imported]"
		}
		available := 100 - len(c.ID) - len(suffix) - 8
		name := ontology.Clip(c.Name, max(10, min(34, available/2)))
		scope := ontology.Clip(c.Scope, max(10, available-ontology.Width(name)))
		fmt.Fprintf(w, "  %s  %s [%s]%s\n", c.ID, name, scope, suffix)
	}
}

func printAmbiguities(w io.Writer, p ontology.Page[ontology.Ambiguity], offset int) {
	printSection(w, "AMBIGUITIES", p.Total, len(p.Items), offset)
	for _, a := range p.Items {
		ids := make([]string, 0, len(a.Concepts.Items))
		for _, c := range a.Concepts.Items {
			ids = append(ids, c.ID)
		}
		label := ontology.Clip(a.Key, 30)
		tail := fmt.Sprintf(" (%d meanings)", a.Concepts.Total)
		fit := strings.Join(ids, " | ")
		if ontology.Width(fit)+ontology.Width(label)+len(tail) > 90 || len(ids) < a.Concepts.Total {
			fit = ids[0] + " | ..."
		}
		fmt.Fprintf(w, "  %q -> %s%s\n", label, fit, tail)
		if fit != strings.Join(ids, " | ") {
			fmt.Fprintf(w, "    Choices: glyph ontology show -- %s\n", shellQuote(a.Key))
		}
	}
}

func relationLabel(rel ontology.RelationPin) string {
	if rel.Origin == ontology.LocalAuthoredLink {
		return "authored glyph link"
	}
	return rel.Provenance
}

func printSection(w io.Writer, title string, total, shown, offset int) {
	switch {
	case total == 0:
		fmt.Fprintf(w, "\n%s (none)\n", title)
	case total == shown && offset == 0:
		fmt.Fprintf(w, "\n%s (%d)\n", title, total)
	case shown > 0:
		fmt.Fprintf(w, "\n%s (%d-%d of %d)\n", title, offset+1, offset+shown, total)
	default:
		fmt.Fprintf(w, "\n%s (0 shown of %d)\n", title, total)
	}
}

func printNestedLinks(w io.Writer, p ontology.Page[string]) {
	for _, id := range p.Items {
		fmt.Fprintf(w, "    authored link: %s\n", ontology.SafeText(id))
	}
	if len(p.Items) < p.Total {
		fmt.Fprintf(w, "    authored links: 1-%d of %d; see glyph ontology export\n", len(p.Items), p.Total)
	}
}

func shellQuote(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-')
	}) < 0 && !strings.HasPrefix(s, "-") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

var (
	errOntologyArg    = errors.New("invalid ontology arguments")
	errUnknownConcept = errors.New("unknown ontology concept")
	errOntologyIO     = errors.New("ontology I/O failed")
)

func ontologyArgs(validate cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := validate(cmd, args); err != nil {
			return fmt.Errorf("%w: %s; see glyph ontology --help", errOntologyArg, err)
		}
		return nil
	}
}

func ontologyOperationError(err error) error {
	for _, kind := range []error{store.ErrOntologyProposal, store.ErrOntologyStale, store.ErrOntologyRevision, store.ErrOntologyCompile} {
		if errors.Is(err, kind) {
			return err
		}
	}
	return fmt.Errorf("%w: %s; check the store or input path and retry", errOntologyIO, err)
}

func ontologyError(err error) (string, string) {
	for _, item := range []struct {
		kind error
		code string
	}{
		{errUnknownConcept, "unknown_concept"}, {errOntologyIO, "io_error"},
		{store.ErrOntologyProposal, "invalid_payload"}, {store.ErrOntologyStale, "stale_input"},
		{store.ErrOntologyRevision, "revision_conflict"}, {store.ErrOntologyCompile, "compile_error"}, {errOntologyArg, "invalid_arguments"},
	} {
		if errors.Is(err, item.kind) {
			return item.code, err.Error()
		}
	}
	return "invalid_arguments", err.Error() + "; see glyph ontology --help"
}

func isOntologyCommand(cmd *cobra.Command, args []string) bool {
	for c := cmd; c != nil; c = c.Parent() {
		if c.Name() == "ontology" {
			return true
		}
	}
	// Cobra can return the root on an unknown subcommand or a flag parse error.
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if !strings.HasPrefix(arg, "-") {
			return arg == "ontology"
		}
	}
	return false
}

func ontologyErrorJSON(args []string) bool {
	flag := jsonFlag
	for _, arg := range args {
		switch arg {
		case "--":
			return config.JSONOutput(flag)
		case "--json", "--json=true":
			flag = true
		case "--json=false":
			flag = false
		}
	}
	return config.JSONOutput(flag)
}
