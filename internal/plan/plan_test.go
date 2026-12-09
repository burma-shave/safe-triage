package plan

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

const hdr = "# Plan: t\n\n- repo: o/r\n- format: 1\n\n" // 5 lines; first action on line 6

func mustParse(t *testing.T, src string) *Plan {
	t.Helper()
	p, err := Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse failed:\n%v\nsource:\n%s", err, src)
	}
	return p
}

func TestExample(t *testing.T) {
	src, err := os.ReadFile("testdata/example.md")
	if err != nil {
		t.Fatal(err)
	}
	p := mustParse(t, string(src))

	if p.Title != "Clarify crash report for #482" || p.Repo != "acme/widget" ||
		p.Summary != "Rewrite #482 into the bug template; label and acknowledge." {
		t.Errorf("header = %q %q %q", p.Title, p.Repo, p.Summary)
	}
	if len(p.Actions) != 3 {
		t.Fatalf("got %d actions, want 3", len(p.Actions))
	}

	a1 := p.Actions[0]
	body := a1.Op.(EditBody).Body
	if a1.ID != "a1" || a1.Issue != 482 ||
		!strings.HasPrefix(body, "## Description\n\n`widget sync` panics") ||
		!strings.Contains(body, "1. Create `~/.widget/config.toml`:\n   ```toml\n   [remotes]\n   ```\n") ||
		!strings.HasSuffix(body, "- macOS 15.2, also reproduced on Ubuntu 24.04 (comment 5)") {
		t.Errorf("a1 = %+v\nbody:\n%s", a1, body)
	}

	want2 := Action{IssueTitle: "widget sync crashes", ID: "a2", Issue: 482, Why: "Confirmed crash with a reliable repro.",
		Op: AddLabels{Labels: []string{"bug", "crash"}}}
	if !reflect.DeepEqual(p.Actions[1], want2) {
		t.Errorf("a2 = %+v, want %+v", p.Actions[1], want2)
	}

	want3 := Action{IssueTitle: "widget sync crashes", ID: "a3", Issue: 482, Why: "Let the reporter know it's been triaged.",
		Op: Comment{Body: "Thanks for the report! I've consolidated the repro steps from the\ncomments into the description above."}}
	if !reflect.DeepEqual(p.Actions[2], want3) {
		t.Errorf("a3 = %+v, want %+v", p.Actions[2], want3)
	}

	if got := Format(p); got != string(src) {
		t.Errorf("Format(example) is not canonical:\n%s", got)
	}
}

// samples has one valid action per type; the registry test checks it covers
// every type.
var samples = map[string]struct {
	src string
	op  Op
}{
	"edit-title":       {"- title: New title\n", EditTitle{Title: "New title"}},
	"edit-body":        {"\n> line one\n>\n>   indented\n", EditBody{Body: "line one\n\n  indented"}},
	"comment":          {"\n> hi @someone\n", Comment{Body: "hi @someone"}},
	"close":            {"- reason: not_planned\n", Close{Reason: "not_planned"}},
	"reopen":           {"", Reopen{}},
	"add-labels":       {"- label: bug\n- label: good first issue\n", AddLabels{Labels: []string{"bug", "good first issue"}}},
	"remove-labels":    {"- label: a, b\n", RemoveLabels{Labels: []string{"a, b"}}},
	"add-assignees":    {"- assignee: octo-cat\n", AddAssignees{Assignees: []string{"octo-cat"}}},
	"remove-assignees": {"- assignee: a\n- assignee: b\n", RemoveAssignees{Assignees: []string{"a", "b"}}},
	"set-milestone":    {"- milestone: 7\n", SetMilestone{Milestone: 7}},
}

func sampleSrc(typ string) string {
	return hdr + "## x1: " + typ + " #1 (T)\n\n- why: because\n" + samples[typ].src
}

func TestEveryTypeHasSample(t *testing.T) {
	for _, typ := range TypeNames() {
		s, ok := samples[typ]
		if !ok {
			t.Errorf("no sample for %q", typ)
			continue
		}
		if s.op.Type() != typ {
			t.Errorf("sample op for %q reports Type() %q", typ, s.op.Type())
		}
	}
}

func TestSamples(t *testing.T) {
	for typ, s := range samples {
		t.Run(typ, func(t *testing.T) {
			p := mustParse(t, sampleSrc(typ))
			want := Action{IssueTitle: "T", ID: "x1", Issue: 1, Why: "because", Op: s.op}
			if !reflect.DeepEqual(p.Actions[0], want) {
				t.Errorf("got %+v, want %+v", p.Actions[0], want)
			}
			roundTrip(t, p)
		})
	}
}

func TestValidVariants(t *testing.T) {
	cases := map[string]struct {
		src  string
		want Action
	}{
		"crlf and trailing spaces": {
			"# Plan: t  \r\n\r\n- repo: o/r \r\n- format: 1\r\n\r\n## a1: reopen #9 (T)  \r\n- why: x  \r\n",
			Action{IssueTitle: "T", ID: "a1", Issue: 9, Why: "x", Op: Reopen{}},
		},
		"body keeps tabs and trailing spaces, quote without space": {
			hdr + "## a1: comment #1 (T)\n- why: x\n>no space\n> \ttab  \n",
			Action{IssueTitle: "T", ID: "a1", Issue: 1, Why: "x", Op: Comment{Body: "no space\n\ttab  "}},
		},
		"nested quote and html in body": {
			hdr + "## a1: comment #1 (T)\n- why: x\n> > quoted\n> <!-- hidden -->\n",
			Action{IssueTitle: "T", ID: "a1", Issue: 1, Why: "x", Op: Comment{Body: "> quoted\n<!-- hidden -->"}},
		},
		"notes and colon in value": {
			hdr + "## a1: close #1 (T)\n- why: a: b\n- note: n1\n- reason: completed\n- note: n2\n",
			Action{IssueTitle: "T", ID: "a1", Issue: 1, Why: "a: b", Notes: []string{"n1", "n2"}, Op: Close{Reason: "completed"}},
		},
		"issue title with parentheses and padding": {
			hdr + "## a1: reopen #1 (  Crash (again) on start )\n- why: x\n",
			Action{IssueTitle: "Crash (again) on start", ID: "a1", Issue: 1, Why: "x", Op: Reopen{}},
		},
		"milestone none": {
			hdr + "## a1: set-milestone #1 (T)\n- why: x\n- milestone: none\n",
			Action{IssueTitle: "T", ID: "a1", Issue: 1, Why: "x", Op: SetMilestone{}},
		},
		"empty edit-body clears description": {
			hdr + "## a1: edit-body #1 (T)\n- why: x\n>\n",
			Action{IssueTitle: "T", ID: "a1", Issue: 1, Why: "x", Op: EditBody{Body: ""}},
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			p := mustParse(t, c.src)
			if len(p.Actions) != 1 || !reflect.DeepEqual(p.Actions[0], c.want) {
				t.Errorf("got %+v, want %+v", p.Actions, c.want)
			}
			roundTrip(t, p)
		})
	}
}

func TestErrors(t *testing.T) {
	act := func(s string) string { return hdr + s }
	cases := []struct {
		name, src string
		line      int
		msg       string
	}{
		{"empty", "", 1, "must start with"},
		{"no title", "hello\n", 1, "must start with"},
		{"title with tab", "# Plan: a\tb\n", 1, "must start with"},
		{"second title", act("# Plan: again\n"), 6, `only one "# Plan:"`},
		{"missing repo", "# Plan: t\n- format: 1\n## a1: reopen #1 (T)\n- why: x\n", 1, `missing required field "repo"`},
		{"bad repo", "# Plan: t\n- repo: o/..\n- format: 1\n## a1: reopen #1 (T)\n- why: x\n", 2, "repo must be"},
		{"repo no slash", "# Plan: t\n- repo: o\n- format: 1\n## a1: reopen #1 (T)\n- why: x\n", 2, "repo must be"},
		{"format 2", "# Plan: t\n- repo: o/r\n- format: 2\n## a1: reopen #1 (T)\n- why: x\n", 3, "unsupported format"},
		{"unknown header field", act("- foo: bar\n## a1: reopen #1 (T)\n- why: x\n"), 6, `unknown field "foo" in the plan header`},
		{"no actions", hdr, 1, "no actions"},
		{"malformed heading", act("## a1 reopen #1\n"), 6, "malformed action heading"},
		{"uppercase id", act("## A1: reopen #1\n- why: x\n"), 6, "malformed action heading"},
		{"issue zero", act("## a1: reopen #0\n- why: x\n"), 6, "malformed action heading"},
		{"missing issue title", act("## a1: reopen #1\n- why: x\n"), 6, "must end with the issue's title in parentheses"},
		{"empty issue title", act("## a1: reopen #1 ( )\n- why: x\n"), 6, "malformed action heading"},
		{"no space before title", act("## a1: reopen #1(T)\n- why: x\n"), 6, "malformed action heading"},
		{"junk after issue number", act("## a1: reopen #1x (T)\n- why: x\n"), 6, "malformed action heading"},
		{"unknown type", act("## a1: delete #1 (T)\n- why: x\n"), 6, `unknown action type "delete"`},
		{"duplicate id", act("## a1: reopen #1 (T)\n- why: x\n## a1: reopen #2 (T)\n- why: x\n"), 8, `duplicate action id "a1"`},
		{"missing why", act("## a1: reopen #1 (T)\n"), 6, `missing required field "why"`},
		{"repeated why", act("## a1: reopen #1 (T)\n- why: x\n- why: y\n"), 8, `"why" may only appear once`},
		{"field for other type", act("## a1: reopen #1 (T)\n- why: x\n- label: bug\n"), 8, `unknown field "label" in a reopen action`},
		{"empty value", act("## a1: reopen #1 (T)\n- why:\n"), 7, "empty value"},
		{"no space after colon", act("## a1: reopen #1 (T)\n- why:x\n"), 7, "malformed field"},
		{"bad key", act("## a1: reopen #1 (T)\n- Why: x\n"), 7, "malformed field"},
		{"missing body", act("## a1: edit-body #1 (T)\n- why: x\n"), 6, "requires body text"},
		{"unexpected body", act("## a1: reopen #1 (T)\n- why: x\n> hi\n"), 8, "does not take body text"},
		{"two body blocks", act("## a1: comment #1 (T)\n- why: x\n> one\n\n> two\n"), 10, "only one body block"},
		{"field after body", act("## a1: comment #1 (T)\n- why: x\n> one\n- note: n\n"), 9, "fields must come before the body"},
		{"body in header", "# Plan: t\n> hi\n", 2, "only allowed inside an action"},
		{"stray text", act("## a1: reopen #1 (T)\n- why: x\nsome text\n"), 8, "unexpected line"},
		{"html comment", act("<!-- hi -->\n## a1: reopen #1 (T)\n- why: x\n"), 6, "unexpected line"},
		{"indented field", act("## a1: reopen #1 (T)\n  - why: x\n"), 7, "unexpected line"},
		{"escape in body", act("## a1: comment #1 (T)\n- why: x\n> \x1b[31mred\n"), 8, "control character U+001B"},
		{"tab outside body", act("## a1: reopen #1 (T)\n- why:\tx\n"), 7, "tab characters"},
		{"bad close reason", act("## a1: close #1 (T)\n- why: x\n- reason: duplicate\n"), 8, "close reason"},
		{"missing labels", act("## a1: add-labels #1 (T)\n- why: x\n"), 6, `at least one "label"`},
		{"dot label", act("## a1: remove-labels #1 (T)\n- why: x\n- label: ..\n"), 8, "invalid label"},
		{"bad assignee", act("## a1: add-assignees #1 (T)\n- why: x\n- assignee: a/b\n"), 8, "invalid GitHub username"},
		{"bad milestone", act("## a1: set-milestone #1 (T)\n- why: x\n- milestone: v2\n"), 8, "milestone must be"},
		{"empty comment", act("## a1: comment #1 (T)\n- why: x\n>\n> \n"), 8, "must not be empty"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse([]byte(c.src))
			var errs Errors
			if !errors.As(err, &errs) {
				t.Fatalf("got err %v, want Errors", err)
			}
			for _, e := range errs {
				if e.Line == c.line && strings.Contains(e.Msg, c.msg) {
					return
				}
			}
			t.Errorf("want error on line %d containing %q, got:\n%v", c.line, c.msg, err)
		})
	}
}

func TestInvalidUTF8(t *testing.T) {
	_, err := Parse([]byte(hdr + "## a1: comment #1 (T)\n- why: x\n> \xff\n"))
	if err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Fatalf("got %v", err)
	}
}

func TestReportsAllErrorsInOrder(t *testing.T) {
	_, err := Parse([]byte(hdr + "## a1: close #1 (T)\n- reason: nope\n## a2: frobnicate #2 (T)\n- why: x\n"))
	errs := err.(Errors)
	if len(errs) != 3 {
		t.Fatalf("want 3 errors, got:\n%v", err)
	}
	for i := 1; i < len(errs); i++ {
		if errs[i].Line < errs[i-1].Line {
			t.Errorf("errors out of order:\n%v", err)
		}
	}
}

func roundTrip(t *testing.T, p *Plan) {
	t.Helper()
	out := Format(p)
	p2, err := Parse([]byte(out))
	if err != nil {
		t.Fatalf("re-parsing formatted plan failed: %v\n%s", err, out)
	}
	if !reflect.DeepEqual(p, p2) {
		t.Fatalf("round trip changed plan:\nbefore %+v\nafter  %+v\nformatted:\n%s", p, p2, out)
	}
	if out2 := Format(p2); out2 != out {
		t.Fatalf("Format not stable:\n%s\n---\n%s", out, out2)
	}
}

func FuzzRoundTrip(f *testing.F) {
	if src, err := os.ReadFile("testdata/example.md"); err == nil {
		f.Add(string(src))
	}
	for typ := range samples {
		f.Add(sampleSrc(typ))
	}
	f.Fuzz(func(t *testing.T, src string) {
		p, err := Parse([]byte(src))
		if err != nil {
			if _, ok := err.(Errors); !ok {
				t.Fatalf("error of type %T, want Errors", err)
			}
			return
		}
		roundTrip(t, p)
	})
}
