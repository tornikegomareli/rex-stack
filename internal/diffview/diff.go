package diffview

import (
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/pmezard/go-difflib/difflib"
	"github.com/sergi/go-diff/diffmatchpatch"
)

// Kind is what a diff line does.
type Kind int

const (
	Equal Kind = iota
	Add
	Del
)

// Span is a run of text with one syntax type.
type Span struct {
	Text string
	Type chroma.TokenType
}

// Line is one line of a file's diff.
type Line struct {
	Kind     Kind
	Old, New int // line numbers from 1, or 0 when the side has no line
	Spans    []Span
	Emph     [][2]int // byte ranges of the changed words, in the line's text
}

// File is the diff of one file.
type File struct {
	Path   string
	Status string // edit, new file, deleted
	Lines  []Line
	Adds   int
	Dels   int
}

const context = 3

// Build compares two texts.
func Build(path, status, oldText, newText string) File {
	oldLines := highlight(path, expandTabs(oldText))
	newLines := highlight(path, expandTabs(newText))
	a, b := texts(oldLines), texts(newLines)

	f := File{Path: path, Status: status}
	m := difflib.NewMatcher(a, b)
	for _, op := range m.GetOpCodes() {
		switch op.Tag {
		case 'e':
			for k := 0; k < op.I2-op.I1; k++ {
				f.Lines = append(f.Lines, Line{Kind: Equal, Old: op.I1 + k + 1, New: op.J1 + k + 1, Spans: newLines[op.J1+k]})
			}
		case 'd', 'i', 'r':
			start := len(f.Lines)
			for i := op.I1; i < op.I2; i++ {
				f.Lines = append(f.Lines, Line{Kind: Del, Old: i + 1, Spans: oldLines[i]})
				f.Dels++
			}
			mid := len(f.Lines)
			for j := op.J1; j < op.J2; j++ {
				f.Lines = append(f.Lines, Line{Kind: Add, New: j + 1, Spans: newLines[j]})
				f.Adds++
			}
			if op.Tag == 'r' {
				emphasize(f.Lines[start:mid], f.Lines[mid:])
			}
		}
	}
	return f
}

// emphasize marks the changed words of lines that were edited, pairing the
// first removed line with the first added line, and so on.
func emphasize(dels, adds []Line) {
	dmp := diffmatchpatch.New()
	for i := 0; i < len(dels) && i < len(adds); i++ {
		a, b := joinSpans(dels[i].Spans), joinSpans(adds[i].Spans)
		diffs := dmp.DiffCleanupSemantic(dmp.DiffMain(a, b, false))
		same := 0
		for _, d := range diffs {
			if d.Type == diffmatchpatch.DiffEqual {
				same += len(strings.TrimSpace(d.Text))
			}
		}
		// Lines that share little are rewrites. Marking every word says nothing.
		if longest := max(len(strings.TrimSpace(a)), len(strings.TrimSpace(b))); longest == 0 || same*10 < longest*4 {
			continue
		}
		ai, bi := 0, 0
		for _, d := range diffs {
			n := len(d.Text)
			switch d.Type {
			case diffmatchpatch.DiffEqual:
				ai, bi = ai+n, bi+n
			case diffmatchpatch.DiffDelete:
				dels[i].Emph = append(dels[i].Emph, [2]int{ai, ai + n})
				ai += n
			case diffmatchpatch.DiffInsert:
				adds[i].Emph = append(adds[i].Emph, [2]int{bi, bi + n})
				bi += n
			}
		}
	}
}

func joinSpans(spans []Span) string {
	var sb strings.Builder
	for _, s := range spans {
		sb.WriteString(s.Text)
	}
	return sb.String()
}

func texts(lines [][]Span) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = joinSpans(l)
	}
	return out
}

// highlight splits a text into lines of syntax spans.
func highlight(path, text string) (lines [][]Span) {
	if text == "" {
		return nil
	}
	text = strings.TrimSuffix(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	want := strings.Count(text, "\n") + 1
	defer func() {
		// Some lexers add a final line break, which would add a line.
		if len(lines) > want {
			lines = lines[:want]
		}
	}()
	lexer := lexers.Match(path)
	if lexer == nil {
		lexer = lexers.Analyse(text)
	}
	var cur []Span
	add := func(t chroma.TokenType, s string) {
		parts := strings.Split(s, "\n")
		for i, p := range parts {
			if i > 0 {
				lines = append(lines, cur)
				cur = nil
			}
			if p != "" {
				cur = append(cur, Span{Text: p, Type: t})
			}
		}
	}
	if lexer == nil {
		add(chroma.Text, text)
	} else if it, err := chroma.Coalesce(lexer).Tokenise(nil, text); err != nil {
		add(chroma.Text, text)
	} else {
		for tok := it(); tok != chroma.EOF; tok = it() {
			add(tok.Type, tok.Value)
		}
	}
	return append(lines, cur)
}

func expandTabs(s string) string {
	if !strings.Contains(s, "\t") {
		return s
	}
	var sb strings.Builder
	col := 0
	for _, r := range s {
		switch r {
		case '\t':
			n := 4 - col%4
			sb.WriteString(strings.Repeat(" ", n))
			col += n
		case '\n':
			sb.WriteRune(r)
			col = 0
		default:
			sb.WriteRune(r)
			col++
		}
	}
	return sb.String()
}
