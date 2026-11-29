package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/54rt1n/glyph/internal/articles"
	"github.com/54rt1n/glyph/internal/ontology"
	"github.com/54rt1n/glyph/internal/store"
	"github.com/spf13/cobra"
)

func articleSourcesCommand() *cobra.Command {
	parent := &cobra.Command{Use: "sources", Short: "Register local .md/.txt files for lazy discovery"}
	for _, add := range []bool{true, false} {
		name, description := "remove", "Unregister files without deleting them"
		if add {
			name, description = "add", "Register explicit local files without compiling"
		}
		parent.AddCommand(&cobra.Command{Use: name + " <path>...", Short: description, Args: ontologyArgs(cobra.MinimumNArgs(1)),
			RunE: func(cmd *cobra.Command, args []string) error {
				proj, st, err := openStore()
				if err != nil {
					return ontologyOperationError(err)
				}
				defer st.Close()
				cwd, err := os.Getwd()
				if err != nil {
					return ontologyOperationError(err)
				}
				paths := []string{}
				var root *os.Root
				if add {
					root, err = os.OpenRoot(proj.Root)
					if err != nil {
						return ontologyOperationError(err)
					}
					defer root.Close()
				}
				for _, arg := range args {
					p, err := articles.CanonicalPath(filepath.Clean(proj.Root), cwd, arg)
					if err != nil {
						return fmt.Errorf("%w: %s", errOntologyArg, err)
					}
					if add {
						src := articles.Inspect(root, p)
						if src.Status != "ready" {
							return fmt.Errorf("%w: article %q is %s; select a regular workspace file up to %d bytes", errOntologyArg, p, src.Status, articles.MaxBytes)
						}
					}
					paths = append(paths, p)
				}
				if err := st.ChangeArticleSources(cmd.Context(), paths, add); err != nil {
					return ontologyOperationError(err)
				}
				if jsonOut() {
					return writeOntologyJSON(cmd, map[string]any{"status": name, "paths": paths})
				}
				fmt.Fprintf(cmd.OutOrStdout(), "article sources: %s %d path(s)\n", name, len(paths))
				return nil
			}})
	}
	parent.AddCommand(&cobra.Command{Use: "list", Short: "List registrations without reading article contents", Args: ontologyArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			proj, st, err := openStore()
			if err != nil {
				return ontologyOperationError(err)
			}
			defer st.Close()
			paths, err := st.ArticlePaths(cmd.Context())
			if err != nil {
				return ontologyOperationError(err)
			}
			root, err := os.OpenRoot(proj.Root)
			if err != nil {
				return ontologyOperationError(err)
			}
			defer root.Close()
			srcs := []articles.Source{}
			for _, p := range paths {
				srcs = append(srcs, articles.Inspect(root, p))
			}
			if jsonOut() {
				return writeOntologyJSON(cmd, map[string]any{"status": "registered", "sources": srcs})
			}
			w := cmd.OutOrStdout()
			fmt.Fprintf(w, "Registered article files (%d; not compiled here)\n", len(srcs))
			for _, s := range srcs {
				fmt.Fprintf(w, "  %s [%s]\n", ontology.Clip(s.Path, 74), s.Status)
			}
			return nil
		}})
	return parent
}

func articleClassificationsCommand(limit, offset *int, maxLimit int) *cobra.Command {
	return &cobra.Command{Use: "articles", Short: "Show evidence-backed topic memberships per article", Args: ontologyArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if *limit < 1 || *limit > maxLimit || *offset < 0 {
				return fmt.Errorf("%w: use --limit 1..%d and nonnegative --offset", errOntologyArg, maxLimit)
			}
			proj, st, err := openStore()
			if err != nil {
				return ontologyOperationError(err)
			}
			defer st.Close()
			index, rev, err := st.EnsureArticles(cmd.Context(), proj)
			if err != nil {
				return articleError(err)
			}
			r := index.Report(rev, "articles", "", *offset, *limit)
			if jsonOut() {
				return writeOntologyJSON(cmd, r)
			}
			printArticleReport(cmd.OutOrStdout(), r, true)
			return nil
		}}
}

func articleError(err error) error {
	return fmt.Errorf("%w: article discovery: %s; check source registration and retry", store.ErrOntologyCompile, err)
}

func printArticleReport(w io.Writer, r articles.Report, standalone bool) {
	switch r.Status {
	case "articles":
		fmt.Fprintln(w, "o--o  ARTICLE CLASSIFICATION")
		printSection(w, "ARTICLES", r.Articles.Total, len(r.Articles.Items), r.Offset)
		for _, a := range r.Articles.Items {
			fmt.Fprintf(w, "  %s [%s]\n", ontology.Clip(a.Path, 72), a.Status)
			if a.Status != "ready" {
				continue
			}
			if a.Title != "" {
				fmt.Fprintf(w, "    %s\n", ontology.Clip(a.Title, 90))
			}
			if a.Topics.Total == 0 {
				fmt.Fprintln(w, "    No salient term selected")
			}
			for _, t := range a.Topics.Items {
				fmt.Fprintf(w, "    %s  %s [salient in this article]\n", t.ID, ontology.Clip(t.Label, 56))
			}
			if len(a.Topics.Items) < a.Topics.Total {
				fmt.Fprintf(w, "    %d-%d of %d local topics; use --limit 12 for all on this page\n", 1, len(a.Topics.Items), a.Topics.Total)
			}
			for _, t := range a.SharedTopics.Items {
				fmt.Fprintf(w, "    %s  %s [shared wording]\n", t.ID, ontology.Clip(t.Label, 59))
			}
			if len(a.SharedTopics.Items) < a.SharedTopics.Total {
				fmt.Fprintf(w, "    %d-%d of %d shared labels; use --limit 24 for all on this page\n", 1, len(a.SharedTopics.Items), a.SharedTopics.Total)
			}
		}
	case "ambiguous_alias":
		fmt.Fprintf(w, "AMBIGUOUS ARTICLE ALIAS: %s\n", ontology.Clip(r.Query, 54))
	case "candidate", "topic", "mention":
		d := r.Detail
		label := "discovered phrase candidate"
		if r.Status == "topic" {
			label = "shared wording; not a semantic group"
		}
		if r.Status == "mention" {
			label = "source-local mention"
		}
		headline := ontology.SafeText(d.Label) + "  " + d.ID
		if ontology.Width(headline) <= 100 {
			fmt.Fprintln(w, headline)
		} else {
			fullLine(w, "", d.Label, "  ")
			fmt.Fprintln(w, "  "+d.ID)
		}
		fmt.Fprintf(w, "  [%s; not a definition or entailment]\n", label)
		if d.Contexts != "" {
			fmt.Fprintln(w, "  "+d.Contexts)
		}
		printSection(w, "ARTICLE PASSAGES", d.Evidence.Total, len(d.Evidence.Items), r.Offset)
		for _, e := range d.Evidence.Items {
			printArticleEvidence(w, e, "  ")
		}
		if d.QualifiedRows.Total > 0 {
			printSection(w, "QUALIFIED SOURCE ROWS (not asserted claims)", d.QualifiedRows.Total, len(d.QualifiedRows.Items), r.Offset)
			for _, row := range d.QualifiedRows.Items {
				fmt.Fprintf(w, "  %s:%d\n", ontology.SafeText(row.Evidence.Path), row.Evidence.LineStart)
				for _, c := range row.Columns {
					fullLine(w, "    ", fmt.Sprintf("%s [header line %d; cell line %d]", strings.TrimSpace(c.Header.Excerpt), c.Header.LineStart, c.Cell.LineStart), "      ")
					for _, line := range ontology.Wrap(c.Cell.Excerpt, 91) {
						fmt.Fprintln(w, "      "+line)
					}
				}
			}
		}
		if d.Mentions.Total > 1 {
			printSection(w, "SOURCE CONTEXTS (no sense merge)", d.Mentions.Total, len(d.Mentions.Items), r.Offset)
			for _, m := range d.Mentions.Items {
				fmt.Fprintf(w, "  %s  %s\n", m.ID, ontology.SafeText(m.Path))
			}
		}
		if d.Aliases.Total > 0 {
			printSection(w, "EXPLICIT ALIASES (source-local)", d.Aliases.Total, len(d.Aliases.Items), r.Offset)
			for _, a := range d.Aliases.Items {
				fmt.Fprintf(w, "  %s = %s [%s]\n", ontology.Clip(a.Term.Text, 30), ontology.Clip(a.Alternative.Text, 30), a.Method)
				printArticleEvidence(w, a.Evidence, "    ")
			}
		}
		if d.CandidateID != "" {
			fmt.Fprintln(w, "Candidate: glyph ontology show "+d.CandidateID)
		}
		if r.Status == "candidate" {
			printSection(w, "SIMILAR PHRASES (suggestions)", d.Neighbors.Total, len(d.Neighbors.Items), r.Offset)
			for _, n := range d.Neighbors.Items {
				fmt.Fprintf(w, "  %s  %s [%s %.3f]\n", n.ID, ontology.Clip(n.Label, 40), strings.ReplaceAll(n.Kind, "_", " "), n.Score)
			}
		}
	default:
		printSection(w, "ARTICLE TERM CANDIDATES", r.Candidates.Total, len(r.Candidates.Items), r.Offset)
		for _, p := range r.Candidates.Items {
			fmt.Fprintf(w, "  %s  %s [%s]\n", p.ID, ontology.Clip(p.Label, 58), articleCount(p.SourceCount))
		}
		printSection(w, "CROSS-ARTICLE SHARED WORDING", r.Topics.Total, len(r.Topics.Items), r.Offset)
		for _, p := range r.Topics.Items {
			fmt.Fprintf(w, "  %s  %s [%s]\n", p.ID, ontology.Clip(p.Label, 58), articleCount(p.SourceCount))
		}
		if r.Registered > 0 {
			fmt.Fprintln(w, "Classify: glyph ontology articles")
		}
	}
	if r.Relations.Total > 0 {
		printSection(w, "EXTRACTED RELATION CANDIDATES (not certified)", r.Relations.Total, len(r.Relations.Items), r.Offset)
		for _, rel := range r.Relations.Items {
			fullLine(w, "  ", fmt.Sprintf("%s --%s--> %s [%s]", rel.Subject.Text, rel.Kind, rel.Object.Text, rel.Method), "    ")
			printArticleEvidence(w, rel.Evidence, "    ")
		}
	}
	if r.Ambiguities.Total > 0 {
		printSection(w, "UNRESOLVED ALIASES", r.Ambiguities.Total, len(r.Ambiguities.Items), r.Offset)
		for _, m := range r.Ambiguities.Items {
			fmt.Fprintf(w, "  %s  %s -> %s\n", m.ID, ontology.Clip(m.Alternative, 18), ontology.Clip(m.Label, 42))
			fmt.Fprintf(w, "    %s:%d\n", ontology.SafeText(m.Path), m.Evidence.LineStart)
		}
	}

	if r.SourceIssues.Total > 0 {
		printSection(w, "UNPROCESSED ARTICLE SOURCES", r.SourceIssues.Total, len(r.SourceIssues.Items), r.Offset)
		for _, e := range r.SourceIssues.Items {
			fmt.Fprintf(w, "  %s [%s]\n", ontology.Clip(e.Path, 76), e.Status)
		}
	}
	fmt.Fprintf(w, "\narticle rev %d | %d/%d processed | %s similarity\n", r.Revision, r.Processed, r.Registered, r.SimilarityMode)
	if standalone && r.NextOffset != nil {
		if r.Status == "articles" {
			fmt.Fprintf(w, "More: glyph ontology articles --limit %d --offset %d\n", r.Limit, *r.NextOffset)
		} else if r.Detail != nil {
			fmt.Fprintf(w, "More: glyph ontology show %s --limit %d --offset %d\n", r.Detail.ID, r.Limit, *r.NextOffset)
		} else if r.Status == "ambiguous_alias" {
			fmt.Fprintf(w, "More: glyph ontology show --limit %d --offset %d -- %s\n", r.Limit, *r.NextOffset, shellQuote(r.Query))
		}
	}
}

func articleCount(n int) string {
	if n == 1 {
		return "1 article"
	}
	return fmt.Sprintf("%d articles", n)
}

func printArticleEvidence(w io.Writer, e articles.Evidence, indent string) {
	fmt.Fprintf(w, "%s%s:%d-%d (bytes %d-%d; %s)\n", indent, ontology.SafeText(e.Path), e.LineStart, e.LineEnd, e.ByteStart, e.ByteEnd, e.Kind)
	for _, line := range ontology.Wrap(e.Excerpt, 94) {
		fmt.Fprintln(w, indent+"  "+line)
	}
}
