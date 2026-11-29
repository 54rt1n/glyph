package articles

import (
	"strings"
)

const (
	maxQualifiedRows     = 24
	maxQualifiedColumns  = 8
	maxQualifiedRowBytes = 4096
)

// QualifiedRow is source presentation, never a definition or relation
// attributed to the compiler. Pair each raw cell with its raw column header.
type QualifiedRow struct {
	Key      string            `json:"key"`
	Label    string            `json:"label"`
	Evidence Evidence          `json:"evidence"`
	Columns  []QualifiedColumn `json:"columns"`
}

type QualifiedColumn struct {
	Header Evidence `json:"header"`
	Cell   Evidence `json:"cell"`
}

type byteRange struct{ start, end int }

// This narrow pipe-table reader requires leading/trailing pipes and a
// delimiter row. It recognizes escaped pipes, but declines unbalanced
// inline-code delimiters and raw pipes in inline code.
func pipeCells(line string) []byteRange {
	if len(line) > maxQualifiedRowBytes {
		return nil
	}
	left := len(line) - len(strings.TrimLeft(line, " \t"))
	right := len(strings.TrimRight(line, " \t\r"))
	if right-left < 2 || line[left] != '|' || line[right-1] != '|' {
		return nil
	}
	start := left + 1
	var cells []byteRange
	escaped, inCode := false, false
	for i := start; i < right; i++ {
		if escaped {
			escaped = false
			continue
		}
		switch line[i] {
		case '\\':
			escaped = true
		case '`':
			inCode = !inCode
		case '|':
			if inCode {
				return nil
			}
			if len(cells) == maxQualifiedColumns {
				return nil
			}
			cells = append(cells, byteRange{start, i})
			start = i + 1
		}
	}
	if escaped || inCode || start != right || len(cells) < 2 {
		return nil
	}
	return cells
}

func delimiterRow(line string, n int) bool {
	ranges := pipeCells(line)
	if len(ranges) != n {
		return false
	}
	for _, r := range ranges {
		v := strings.TrimSpace(line[r.start:r.end])
		v = strings.TrimSuffix(strings.TrimPrefix(v, ":"), ":")
		if len(v) < 3 || strings.Trim(v, "-") != "" {
			return false
		}
	}
	return true
}

type tableState struct {
	header    []Evidence
	last      int
	separator int
}

func literalCell(path, raw string, line, paragraph int, r byteRange, kind string) Evidence {
	return Evidence{Path: path, LineStart: line, LineEnd: line, ByteStart: r.start + 1, ByteEnd: r.end + 1,
		Paragraph: paragraph, Kind: kind, Excerpt: raw[r.start:r.end]}
}

// observe only sees table-shaped lines admitted by the article parser.
// A noncontiguous/malformed row ends the active table.
func (t *tableState) observe(path string, lines []string, line, para int) (cells []QualifiedColumn, skip bool) {
	raw := lines[line-1]
	spans := pipeCells(raw)
	if len(spans) > 0 && line < len(lines) && delimiterRow(lines[line], len(spans)) {
		t.header = make([]Evidence, 0, len(spans))
		for _, r := range spans {
			e := literalCell(path, raw, line, para, r, "table_header")
			if strings.TrimSpace(e.Excerpt) == "" {
				t.header = nil
				break
			}
			t.header = append(t.header, e)
		}
		t.last, t.separator = line, line+1
		return nil, true
	}
	if line == t.separator {
		t.last = line
		return nil, true
	}
	if len(spans) == 0 || line != t.last+1 || len(spans) != len(t.header) {
		t.header = nil
		return nil, false
	}
	t.last = line
	for i, r := range spans {
		cells = append(cells, QualifiedColumn{Header: t.header[i], Cell: literalCell(path, raw, line, para, r, "table_cell")})
	}
	return cells, false
}

func qualifiedRow(path, raw, label string, line, para int, columns []QualifiedColumn) QualifiedRow {
	return QualifiedRow{Key: termKey(label), Label: label, Columns: columns,
		Evidence: literalCell(path, raw, line, para, byteRange{0, len(raw)}, "qualified_table_row")}
}
