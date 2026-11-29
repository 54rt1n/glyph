package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/54rt1n/glyph/internal/ontology"
	"github.com/54rt1n/glyph/internal/store"
)

const defaultConnections = 2

func topicCommand(tag string, untagged bool) string {
	cmd := "glyph ontology"
	if untagged {
		return cmd + " --untagged"
	}
	if strings.HasPrefix(tag, "-") {
		return cmd + " --tag=" + topicArg(tag)
	}
	return cmd + " --tag " + topicArg(tag)
}

// Use an ASCII-only Bash spelling when raw tag characters cannot safely
// be copied into a terminal command.
func topicArg(tag string) string {
	if ontology.SafeText(tag) == tag {
		return shellQuote(tag)
	}
	var buf strings.Builder
	buf.WriteString("$'")
	for i := range len(tag) {
		fmt.Fprintf(&buf, `\x%02x`, tag[i])
	}
	buf.WriteByte('\'')
	return buf.String()
}

func topicName(t store.AuthoredTopic) string {
	if t.Untagged {
		return "untagged"
	}
	if t.Tag == "" {
		return "(empty tag)"
	}
	return t.Tag
}

// fullLine wraps a display record without abbreviating its source text.
func fullLine(w io.Writer, prefix, value, continuation string) {
	if value == "" {
		fmt.Fprintln(w, strings.TrimRight(prefix, " "))
		return
	}
	if ontology.Width(prefix) >= 82 {
		for _, line := range ontology.Wrap(prefix, 100) {
			fmt.Fprintln(w, line)
		}
		prefix = continuation
	}
	// Prefer the first row's width; continuing rows have no repeated metadata.
	width := 100 - max(ontology.Width(prefix), ontology.Width(continuation))
	lines := ontology.Wrap(value, width)
	if len(lines) == 0 {
		fmt.Fprintln(w, strings.TrimRight(prefix, " "))
	}
	for i, line := range lines {
		if i == 0 {
			fmt.Fprintln(w, prefix+line)
		} else {
			fmt.Fprintln(w, continuation+line)
		}
	}
}

func printAuthoredEntry(w io.Writer, e store.AuthoredEntry) {
	prefix := "  " + ontology.SafeText(e.ID)
	if e.Type != "" {
		prefix += " [" + ontology.SafeText(e.Type) + "]"
	}
	if e.Starred {
		prefix += " *"
	}
	fullLine(w, prefix+"  ", e.Summary, "    ")
}

func printAuthoredTopics(w io.Writer, r store.TopicReport) {
	fullLine(w, "o--o  ", fmt.Sprintf("%s | %d glyphs | %d authored links", r.Workspace, r.GlyphCount, r.LinkCount), "      ")
	var readID string
	var showStar bool
	displayed := map[string]bool{}
	remember := func(es []store.AuthoredEntry) {
		for _, e := range es {
			showStar = showStar || e.Starred
			displayed[e.ID] = true
		}
		if readID == "" && len(es) > 0 {
			readID = es[0].ID
		}
	}
	more := "glyph ontology"
	switch r.View {
	case "glyph":
		fmt.Fprintln(w, "\nAUTHORED GLYPH")
		for _, e := range r.Entries {
			printAuthoredEntry(w, e)
		}
		remember(r.Entries)
	case "topic":
		more = topicCommand(r.Focus.Tag, r.Focus.Untagged)
		printSection(w, "TOPIC: "+ontology.SafeText(topicName(*r.Focus)), r.EntryCount, len(r.Entries), r.Offset)
		if r.EntryCount == 0 && !r.Focus.Untagged {
			fmt.Fprintln(w, "  No glyphs have this exact tag; list available tags with glyph ontology --all-tags.")
		}
		for _, e := range r.Entries {
			printAuthoredEntry(w, e)
		}
		remember(r.Entries)
	default:
		if r.AllTags {
			more += " --all-tags"
		}
		printSection(w, "TOPICS", r.TopicCount, len(r.Topics), r.Offset)
		for _, t := range r.Topics {
			fullLine(w, "  ", fmt.Sprintf("%-4d %s", t.Count, topicName(t)), "       ")
		}
		if r.HiddenTagCount > 0 {
			fmt.Fprintf(w, "  %d batch/status tag names hidden in this directory; use --all-tags.\n", r.HiddenTagCount)
		}
		if r.UntaggedCount > 0 {
			fmt.Fprintf(w, "  %d untagged glyphs: glyph ontology --untagged\n", r.UntaggedCount)
		}
		if len(r.Previews) > 0 {
			fmt.Fprintln(w, "\nTOPIC PREVIEWS (up to two glyphs each)")
		}
		for _, p := range r.Previews {
			fullLine(w, "  ", fmt.Sprintf("%s - %d of %d", topicName(p.AuthoredTopic), len(p.Entries), p.Count), "    ")
			for _, e := range p.Entries {
				printAuthoredEntry(w, e)
			}
			remember(p.Entries)
			fmt.Fprintln(w, "    Open: "+ontology.SafeText(topicCommand(p.Tag, p.Untagged)))
		}
	}
	if len(r.Previews) > 0 || len(r.Entries) > 0 {
		fmt.Fprintf(w, "\nCONNECTIONS (%d of %d touching displayed glyphs)\n", len(r.Connections), r.EligibleConnections)
		for _, e := range r.Connections {
			fullLine(w, "  From "+ontology.SafeText(e.From.ID)+"  ", e.From.Summary, "    ")
			fullLine(w, "    --[", e.Kind+"]-->", "      ")
			fullLine(w, "  To   "+ontology.SafeText(e.To.ID)+"  ", e.To.Summary, "    ")
		}
	}
	fmt.Fprintln(w)
	if readID != "" {
		fmt.Fprintln(w, "Read: glyph show "+shellQuote(readID))
		explore := readID
		if len(r.Connections) > 0 {
			e := r.Connections[0]
			explore = e.From.ID
			if !displayed[explore] {
				explore = e.To.ID
			}
		}
		if r.EligibleConnections > 0 {
			fmt.Fprintln(w, "Explore links: glyph related "+shellQuote(explore))
		}
		switch {
		case showStar && len(r.Connections) > 0:
			fmt.Fprintln(w, "* starred; arrows follow stored direction.")
		case showStar:
			fmt.Fprintln(w, "* starred.")
		case len(r.Connections) > 0:
			fmt.Fprintln(w, "Arrows follow stored direction.")
		}
	}
	if r.NextOffset != nil {
		if r.ConnectionLimit != defaultConnections {
			more += fmt.Sprintf(" --connections %d", r.ConnectionLimit)
		}
		fmt.Fprintf(w, "More: %s --limit %d --offset %d\n", ontology.SafeText(more), r.Limit, *r.NextOffset)
	}
	if r.View == "topics" {
		fmt.Fprintln(w, "Other views: glyph ontology --view concepts | glyph ontology articles")
	}
}
