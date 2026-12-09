package plan

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	headingRe = regexp.MustCompile(`^## ([a-z0-9][a-z0-9-]*): ([a-z][a-z-]*) #([1-9][0-9]{0,9})(.*)$`)
	keyRe     = regexp.MustCompile(`^[a-z][a-z-]*$`)
	repoRe    = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9._-]+$`)
)

// Parse parses and validates a plan. On failure the error is of type Errors
// and lists every problem found.
func Parse(src []byte) (*Plan, error) {
	if !utf8.Valid(src) {
		return nil, Errors{{Msg: "plan is not valid UTF-8"}}
	}
	p := &parser{ids: map[string]int{}}
	lines := strings.Split(strings.ReplaceAll(string(src), "\r\n", "\n"), "\n")
	for i, line := range lines {
		if !p.line(i+1, line) {
			break
		}
	}
	plan := p.finish()
	if len(p.errs) > 0 {
		slices.SortStableFunc(p.errs, func(a, b Error) int { return cmp.Compare(a.Line, b.Line) })
		return nil, p.errs
	}
	return plan, nil
}

type field struct {
	key, value string
	line       int
}

// section is the raw content of the plan header or of one action.
type section struct {
	line      int // line of the heading
	fields    []field
	body      []string
	bodyLine  int  // line of the first body line; 0 if no body
	bodyEnded bool // a non-body line followed the body

	// Action sections only.
	id, typ    string
	issue      int
	issueTitle string
	invalid    bool // heading was malformed or type unknown; skip validation
}

func (s *section) text() string { return strings.Join(s.body, "\n") }

type parser struct {
	errs    Errors
	title   string
	header  *section // nil until "# Plan:" is seen
	actions []*section
	cur     *section
	ids     map[string]int // action id -> line
}

func (p *parser) errorf(line int, format string, args ...any) {
	p.errs = append(p.errs, Error{Line: line, Msg: fmt.Sprintf(format, args...)})
}

// line processes one source line. It returns false if parsing cannot
// usefully continue.
func (p *parser) line(n int, s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) && r != '\t' {
			p.errorf(n, "control character %U is not allowed", r)
			return true
		}
	}

	if p.header == nil {
		t := strings.TrimRight(s, " ")
		if t == "" {
			return true
		}
		title, ok := strings.CutPrefix(t, "# Plan: ")
		if strings.ContainsRune(t, '\t') {
			ok = false
		}
		if !ok || strings.TrimSpace(title) == "" {
			p.errorf(n, `a plan must start with "# Plan: <title>"`)
			return false
		}
		p.title = strings.TrimSpace(title)
		p.header = &section{line: n}
		p.cur = p.header
		return true
	}

	// Body lines are kept verbatim apart from the "> " prefix.
	if strings.HasPrefix(s, ">") {
		p.bodyLine(n, s)
		return true
	}
	if p.cur.bodyLine != 0 {
		p.cur.bodyEnded = true
	}

	s = strings.TrimRight(s, " ")
	if strings.ContainsRune(s, '\t') {
		p.errorf(n, "tab characters are only allowed in body text")
		return true
	}
	switch {
	case s == "":
	case strings.HasPrefix(s, "## "):
		p.heading(n, s)
	case strings.HasPrefix(s, "- "):
		p.field(n, s)
	case strings.HasPrefix(s, "# "):
		p.errorf(n, `only one "# Plan:" heading is allowed`)
	default:
		p.errorf(n, `unexpected line; expected "## <id>: <type> #<issue>", "- <key>: <value>" or "> <body text>"`)
	}
	return true
}

func (p *parser) bodyLine(n int, s string) {
	a := p.cur
	switch {
	case a == p.header:
		p.errorf(n, "body text is only allowed inside an action")
		return
	case a.bodyEnded:
		p.errorf(n, `an action may have only one body block; use a line containing just ">" for blank lines inside the body`)
		return
	}
	if a.bodyLine == 0 {
		a.bodyLine = n
	}
	text := strings.TrimPrefix(s, ">")
	text = strings.TrimPrefix(text, " ")
	a.body = append(a.body, text)
}

func (p *parser) heading(n int, s string) {
	a := &section{line: n}
	p.actions = append(p.actions, a)
	p.cur = a

	m := headingRe.FindStringSubmatch(s)
	if m == nil {
		a.invalid = true
		p.errorf(n, `malformed action heading; expected "## <id>: <type> #<issue> (<issue title>)", e.g. "## a1: close #123 (Crash on startup)"`)
		return
	}
	a.id, a.typ = m[1], m[2]
	a.issue, _ = strconv.Atoi(m[3]) // at most 10 digits; cannot fail
	switch rest := m[4]; {
	case rest == "":
		p.errorf(n, `action heading must end with the issue's title in parentheses, e.g. "## %s: %s #%d (Crash on startup)"`, a.id, a.typ, a.issue)
	case !strings.HasPrefix(rest, " (") || !strings.HasSuffix(rest, ")") || strings.TrimSpace(rest[2:len(rest)-1]) == "":
		p.errorf(n, `malformed action heading; expected "## <id>: <type> #<issue> (<issue title>)", e.g. "## a1: close #123 (Crash on startup)"`)
	default:
		a.issueTitle = strings.TrimSpace(rest[2 : len(rest)-1])
	}
	if _, ok := specs[a.typ]; !ok {
		a.invalid = true
		p.errorf(n, "unknown action type %q (supported: %s)", a.typ, strings.Join(TypeNames(), ", "))
	}
	if prev, ok := p.ids[a.id]; ok {
		p.errorf(n, "duplicate action id %q (first used on line %d)", a.id, prev)
	} else {
		p.ids[a.id] = n
	}
}

func (p *parser) field(n int, s string) {
	a := p.cur
	if a.bodyLine != 0 {
		p.errorf(n, "fields must come before the body")
		return
	}
	key, val, ok := strings.Cut(s[len("- "):], ":")
	if !ok || !keyRe.MatchString(key) || (val != "" && val[0] != ' ') {
		p.errorf(n, `malformed field; expected "- <key>: <value>" with a lowercase key`)
		return
	}
	val = strings.TrimSpace(val)
	if val == "" {
		p.errorf(n, "field %q has an empty value", key)
		return
	}
	a.fields = append(a.fields, field{key, val, n})
}

func (p *parser) finish() *Plan {
	if p.header == nil {
		if len(p.errs) == 0 {
			p.errorf(1, `a plan must start with "# Plan: <title>"`)
		}
		return nil
	}

	h := p.header
	plan := &Plan{Title: p.title}
	p.checkKeys(h, "the plan header", "repo", "format", "summary", "note")
	if f, ok := p.one(h, "repo"); ok {
		owner, name, _ := strings.Cut(f.value, "/")
		if !repoRe.MatchString(f.value) || name == "." || name == ".." || strings.HasPrefix(owner, "-") {
			p.errorf(f.line, `repo must be "owner/name", got %q`, f.value)
		}
		plan.Repo = f.value
	}
	if f, ok := p.one(h, "format"); ok && f.value != strconv.Itoa(FormatVersion) {
		p.errorf(f.line, "unsupported format %q; expected %d", f.value, FormatVersion)
	}
	if f, ok := p.optional(h, "summary"); ok {
		plan.Summary = f.value
	}
	plan.Notes = p.all(h, "note")

	if len(p.actions) == 0 {
		p.errorf(h.line, "plan has no actions")
	}
	for _, s := range p.actions {
		if !s.invalid {
			plan.Actions = append(plan.Actions, p.action(s))
		}
	}
	return plan
}

func (p *parser) action(s *section) Action {
	sp := specs[s.typ]
	p.checkKeys(s, "a "+s.typ+" action", append([]string{"why", "note"}, sp.keys...)...)
	a := Action{ID: s.id, Issue: s.issue, IssueTitle: s.issueTitle, Notes: p.all(s, "note")}
	if f, ok := p.one(s, "why"); ok {
		a.Why = f.value
	}
	switch {
	case sp.body && s.bodyLine == 0:
		p.errorf(s.line, `a %s action requires body text (lines starting with ">")`, s.typ)
	case !sp.body && s.bodyLine != 0:
		p.errorf(s.bodyLine, "a %s action does not take body text", s.typ)
	}
	a.Op = sp.build(p, s)
	return a
}

// Field accessors. Each reports its own errors.

func (p *parser) checkKeys(s *section, where string, allowed ...string) {
	for _, f := range s.fields {
		if !slices.Contains(allowed, f.key) {
			p.errorf(f.line, "unknown field %q in %s (allowed: %s)", f.key, where, strings.Join(allowed, ", "))
		}
	}
}

func (p *parser) matching(s *section, key string) []field {
	var out []field
	for _, f := range s.fields {
		if f.key == key {
			out = append(out, f)
		}
	}
	return out
}

// one returns the single field with key, reporting an error if it is
// missing or repeated.
func (p *parser) one(s *section, key string) (field, bool) {
	fs := p.matching(s, key)
	if len(fs) == 0 {
		p.errorf(s.line, "missing required field %q", key)
		return field{}, false
	}
	return p.single(fs)
}

// optional is like one but a missing field is not an error.
func (p *parser) optional(s *section, key string) (field, bool) {
	fs := p.matching(s, key)
	if len(fs) == 0 {
		return field{}, false
	}
	return p.single(fs)
}

func (p *parser) single(fs []field) (field, bool) {
	if len(fs) > 1 {
		p.errorf(fs[1].line, "field %q may only appear once (first on line %d)", fs[0].key, fs[0].line)
		return field{}, false
	}
	return fs[0], true
}

// many returns all fields with key, reporting an error if there are none.
func (p *parser) many(s *section, key string) []field {
	fs := p.matching(s, key)
	if len(fs) == 0 {
		p.errorf(s.line, "at least one %q field is required", key)
	}
	return fs
}

// all returns the values of all fields with key; none is fine.
func (p *parser) all(s *section, key string) []string {
	var out []string
	for _, f := range p.matching(s, key) {
		out = append(out, f.value)
	}
	return out
}
