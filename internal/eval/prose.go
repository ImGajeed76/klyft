package eval

import "strings"

// Span is a run of text, never HTML. A link's destination is checked by the
// renderer in the same way as a standalone link.
type Span struct {
	Kind   string
	Text   string
	Href   string
	NewTab bool
}

// Prose is the inline presentation of an authored string. When there are no
// marks the caller can use the original string without allocating any spans.
type Prose []Span

// EvalProse keeps the original interpolated text for validation and for the
// confirmation fingerprint. Only the author's literals can set formatting.
// Each program occupies one ordinary letter in the syntax, even if the
// eventual value is empty or contains a closing delimiter.
func (t *Template) EvalProse(scope Scope) (string, Prose, error) {
	if t.single || !strings.ContainsAny(t.src, "*[`") {
		raw, err := t.EvalString(scope)
		return raw, nil, err
	}
	marks := t.proseMarks()
	if len(marks) == 0 {
		raw, err := t.EvalString(scope)
		return raw, nil, err
	}
	// Map boundaries in the authored pattern to offsets in the rendered text.
	// This also lets a single pair of markers enclose several substitutions.
	offsets := make([]int, 0, len(t.src)+1)
	var b strings.Builder
	for _, p := range t.parts {
		if p.program == nil {
			for i := range len(p.literal) {
				offsets = append(offsets, b.Len()+i)
			}
			b.WriteString(p.literal)
			continue
		}
		v, err := run(p.program, scope)
		if err != nil {
			return "", nil, err
		}
		offsets = append(offsets, b.Len())
		b.WriteString(Stringify(v))
	}
	offsets = append(offsets, b.Len())
	raw := b.String()
	spans := make(Prose, 0, 2*len(marks)+1)
	start := 0
	for _, m := range marks {
		if start < offsets[m.start] {
			spans = append(spans, Span{Text: raw[start:offsets[m.start]]})
		}
		span := Span{Kind: m.kind, Text: raw[offsets[m.left]:offsets[m.right]]}
		if m.kind == linkMark {
			span.Href = raw[offsets[m.right+2]:offsets[m.end-1]]
		}
		spans = append(spans, span)
		start = offsets[m.end]
	}
	if start < len(raw) {
		spans = append(spans, Span{Text: raw[start:]})
	}
	return raw, spans, nil
}

const linkMark = "link"

type inlineMark struct {
	kind                    string
	start, left, right, end int
}

// Marks are deliberately flat. Unmatched delimiters stay ordinary text.
func inlineMarks(s string) []inlineMark {
	var marks []inlineMark
	for i := 0; i < len(s); {
		m, ok := readMark(s, i)
		if !ok {
			i++
			continue
		}
		marks = append(marks, m)
		i = m.end
	}
	return marks
}

func readMark(s string, i int) (inlineMark, bool) {
	m := inlineMark{start: i}
	delim := s[i : i+1]
	switch delim {
	case "*":
		m.kind = "italic"
		if strings.HasPrefix(s[i:], "**") {
			m.kind = "bold"
			delim = "**"
		}
	case "`":
		m.kind = "code"
	case "[":
		m.kind = linkMark
		delim = "]"
	default:
		return m, false
	}
	m.left = i + len(delim)
	n := strings.Index(s[m.left:], delim)
	if n <= 0 {
		return m, false
	}
	m.right = m.left + n
	m.end = m.right + len(delim)
	if m.kind == linkMark {
		if !strings.HasPrefix(s[m.end:], "(") {
			return m, false
		}
		closeAt := linkClose(s[m.end+1:])
		if closeAt <= 0 {
			return m, false
		}
		m.end += closeAt + 2
	}
	return m, true
}

// A URL may contain balanced parentheses. Only authored parentheses occur
// here, so punctuation in a substituted value cannot end the destination.
func linkClose(destination string) int {
	depth := 0
	for i, ch := range destination {
		switch ch {
		case '(':
			depth++
		case ')':
			if depth == 0 {
				return i
			}
			depth--
		}
	}
	return -1
}

func (t *Template) proseMarks() []inlineMark {
	var syntax strings.Builder
	for _, p := range t.parts {
		if p.program == nil {
			syntax.WriteString(p.literal)
		} else {
			syntax.WriteByte('x')
		}
	}
	return inlineMarks(syntax.String())
}

// LinkDeps identifies just the programs that contribute to link
// destinations. An expression inside a code span cannot create a URL.
func (t *Template) LinkDeps() []string {
	marks := t.proseMarks()
	deps := map[string]bool{}
	pos := 0
	for _, p := range t.parts {
		if p.program == nil {
			pos += len(p.literal)
			continue
		}
		for len(marks) > 0 && marks[0].end <= pos {
			marks = marks[1:]
		}
		if len(marks) > 0 && marks[0].kind == linkMark && pos >= marks[0].right+2 {
			for _, name := range p.program.deps {
				deps[name] = true
			}
		}
		pos++
	}
	return sortedKeys(deps)
}
