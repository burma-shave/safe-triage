package executor

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/burma-shave/safe-issue-triage/internal/plan"
)

type call struct {
	Method, Path, Body string
}

// fakeGitHub records requests and answers them with respond (default 200 {}).
type fakeGitHub struct {
	calls   []call
	respond func(c call) (int, string)
}

func newFake(t *testing.T, respond func(c call) (int, string)) (*Client, *fakeGitHub) {
	t.Helper()
	f := &fakeGitHub{respond: respond}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Errorf("Authorization header = %q", got)
		}
		body, _ := io.ReadAll(r.Body)
		c := call{r.Method, r.URL.EscapedPath(), string(body)}
		f.calls = append(f.calls, c)
		status, resp := 200, "{}"
		if f.respond != nil {
			status, resp = f.respond(c)
		}
		w.WriteHeader(status)
		io.WriteString(w, resp)
	}))
	t.Cleanup(srv.Close)
	return &Client{BaseURL: srv.URL, Token: "test-token", HTTP: srv.Client()}, f
}

func mustParse(t *testing.T, src string) *plan.Plan {
	t.Helper()
	p, err := plan.Parse([]byte(src))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return p
}

const allTypesPlan = `# Plan: every action type

- repo: acme/widget
- format: 1

## a1: edit-title #1 (T)
- why: x
- title: New "title"

## a2: edit-body #2 (T)
- why: x

> line 1
>
> line 3

## a3: comment #3 (T)
- why: x

> hi

## a4: close #4 (T)
- why: x
- reason: not_planned

## a5: reopen #5 (T)
- why: x

## a6: add-labels #6 (T)
- why: x
- label: bug
- label: good first issue

## a7: remove-labels #7 (T)
- why: x
- label: needs triage
- label: a/b

## a8: add-assignees #8 (T)
- why: x
- assignee: octocat

## a9: remove-assignees #9 (T)
- why: x
- assignee: octocat

## a10: set-milestone #10 (T)
- why: x
- milestone: 3

## a11: set-milestone #11 (T)
- why: x
- milestone: none
`

func TestEveryActionType(t *testing.T) {
	p := mustParse(t, allTypesPlan)

	seen := map[string]bool{}
	for _, a := range p.Actions {
		seen[a.Op.Type()] = true
	}
	for _, typ := range plan.TypeNames() {
		if !seen[typ] {
			t.Errorf("allTypesPlan does not cover %q", typ)
		}
	}

	c, f := newFake(t, func(c call) (int, string) {
		if strings.HasSuffix(c.Path, "/assignees") && c.Method == "POST" {
			return 201, `{"assignees":[{"login":"OctoCat"}]}`
		}
		return 200, "{}"
	})
	results := Execute(context.Background(), c, p, nil)
	for _, r := range results {
		if r.Status != Succeeded {
			t.Errorf("%s: %s %s", r.Action.ID, r.Status, r.Error)
		}
	}

	const base = "/repos/acme/widget/issues/"
	want := []call{
		{"PATCH", base + "1", `{"title":"New \"title\""}`},
		{"PATCH", base + "2", `{"body":"line 1\n\nline 3"}`},
		{"POST", base + "3/comments", `{"body":"hi"}`},
		{"PATCH", base + "4", `{"state":"closed","state_reason":"not_planned"}`},
		{"PATCH", base + "5", `{"state":"open"}`},
		{"POST", base + "6/labels", `{"labels":["bug","good first issue"]}`},
		{"DELETE", base + "7/labels/needs%20triage", ""},
		{"DELETE", base + "7/labels/a%2Fb", ""},
		{"POST", base + "8/assignees", `{"assignees":["octocat"]}`},
		{"DELETE", base + "9/assignees", `{"assignees":["octocat"]}`},
		{"PATCH", base + "10", `{"milestone":3}`},
		{"PATCH", base + "11", `{"milestone":null}`},
	}
	if !reflect.DeepEqual(f.calls, want) {
		t.Errorf("requests:\n%s\nwant:\n%s", fmtCalls(f.calls), fmtCalls(want))
	}
}

func fmtCalls(cs []call) string {
	var b strings.Builder
	for _, c := range cs {
		b.WriteString(c.Method + " " + c.Path + " " + c.Body + "\n")
	}
	return b.String()
}

const threeComments = `# Plan: t

- repo: acme/widget
- format: 1

## a1: comment #1 (T)
- why: x

> one

## a2: comment #2 (T)
- why: x

> two

## a3: comment #3 (T)
- why: x

> three
`

func TestStopsAtFirstFailure(t *testing.T) {
	c, f := newFake(t, func(c call) (int, string) {
		if strings.Contains(c.Path, "/issues/2/") {
			return 422, `{"message":"Validation Failed","errors":[{"resource":"IssueComment","field":"body","code":"custom","message":"body is too long"}]}`
		}
		return 201, "{}"
	})
	var progress []Status
	results := Execute(context.Background(), c, mustParse(t, threeComments), func(r Result) {
		progress = append(progress, r.Status)
	})

	got := []Status{results[0].Status, results[1].Status, results[2].Status}
	if !reflect.DeepEqual(got, []Status{Succeeded, Failed, NotRun}) {
		t.Errorf("statuses = %v", got)
	}
	if !reflect.DeepEqual(progress, []Status{Succeeded, Failed}) {
		t.Errorf("progress = %v", progress)
	}
	if want := "422 Validation Failed: body is too long"; results[1].Error != want {
		t.Errorf("error = %q, want %q", results[1].Error, want)
	}
	if len(f.calls) != 2 {
		t.Errorf("made %d requests, want 2", len(f.calls))
	}
	if o := Outcome(results, false); o != "failed (1 of 3 actions succeeded)" {
		t.Errorf("outcome = %q", o)
	}
}

func TestCancelledBeforeStart(t *testing.T) {
	c, f := newFake(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	results := Execute(ctx, c, mustParse(t, threeComments), nil)
	for _, r := range results {
		if r.Status != NotRun {
			t.Errorf("%s: %s", r.Action.ID, r.Status)
		}
	}
	if len(f.calls) != 0 {
		t.Errorf("made %d requests", len(f.calls))
	}
}

const removeLabelPlan = `# Plan: t

- repo: acme/widget
- format: 1

## a1: remove-labels #1 (T)
- why: x
- label: stale
`

func TestRemoveLabelNotOnIssueIsNoop(t *testing.T) {
	c, _ := newFake(t, func(call) (int, string) { return 404, `{"message":"Label does not exist"}` })
	r := Execute(context.Background(), c, mustParse(t, removeLabelPlan), nil)[0]
	if r.Status != Succeeded || len(r.Notes) != 1 || !strings.Contains(r.Notes[0], `"stale" was not on the issue`) {
		t.Errorf("got %+v", r)
	}
}

func TestRemoveLabelOtherNotFoundFails(t *testing.T) {
	c, _ := newFake(t, func(call) (int, string) { return 404, `{"message":"Not Found"}` })
	r := Execute(context.Background(), c, mustParse(t, removeLabelPlan), nil)[0]
	if r.Status != Failed || r.Error != `removing label "stale": 404 Not Found` {
		t.Errorf("got %+v", r)
	}
}

func TestAddAssigneesSilentlySkipped(t *testing.T) {
	src := "# Plan: t\n- repo: acme/widget\n- format: 1\n## a1: add-assignees #1 (T)\n- why: x\n- assignee: alice\n- assignee: bob\n"
	c, _ := newFake(t, func(call) (int, string) { return 201, `{"assignees":[{"login":"alice"}]}` })
	r := Execute(context.Background(), c, mustParse(t, src), nil)[0]
	if r.Status != Failed || !strings.Contains(r.Error, "did not assign bob") {
		t.Errorf("got %+v", r)
	}
}

func TestAPIErrorWithoutBody(t *testing.T) {
	c, _ := newFake(t, func(call) (int, string) { return 502, "<html>bad gateway</html>" })
	r := Execute(context.Background(), c, mustParse(t, threeComments), nil)[0]
	if r.Error != "502 Bad Gateway" {
		t.Errorf("error = %q", r.Error)
	}
}

func TestVisible(t *testing.T) {
	got := Visible("a‮b\x1b[0m​c d\te\n")
	want := "a<U+202E>b<U+001B>[0m<U+200B>c<U+2028>d\te\n"
	if got != want {
		t.Errorf("Visible = %q, want %q", got, want)
	}
}

func TestSummary(t *testing.T) {
	if got := Summary(mustParse(t, threeComments)); got != "3 actions on acme/widget: 3 comment" {
		t.Errorf("Summary = %q", got)
	}
}

func TestRenderResult(t *testing.T) {
	p := mustParse(t, threeComments)
	results := []Result{
		{Action: p.Actions[0], Status: Succeeded, Notes: []string{"a note"}},
		{Action: p.Actions[1], Status: Failed, Error: "422 Validation Failed:\nmulti\nline"},
		{Action: p.Actions[2], Status: NotRun},
	}
	got := RenderResult(p, "plan.md", time.Date(2026, 12, 9, 15, 42, 10, 0, time.UTC), results, false)
	want := `# Result: t

- repo: acme/widget
- plan: plan.md
- executed-at: 2026-12-09T15:42:10Z
- outcome: failed (1 of 3 actions succeeded)

## a1: comment #1 (T)

- status: succeeded
- note: a note

## a2: comment #2 (T)

- status: failed
- error: 422 Validation Failed: multi line

## a3: comment #3 (T)

- status: not-run
`
	if got != want {
		t.Errorf("RenderResult:\n%s\nwant:\n%s", got, want)
	}
}

func TestOutcome(t *testing.T) {
	ok := Result{Status: Succeeded}
	nr := Result{Status: NotRun}
	cases := []struct {
		results []Result
		aborted bool
		want    string
	}{
		{[]Result{ok, ok}, false, "succeeded"},
		{[]Result{nr, nr}, true, "aborted"},
		{[]Result{ok, nr}, false, "interrupted (1 of 2 actions succeeded)"},
		{[]Result{ok, {Status: Failed}}, false, "failed (1 of 2 actions succeeded)"},
	}
	for _, c := range cases {
		if got := Outcome(c.results, c.aborted); got != c.want {
			t.Errorf("Outcome(%v, %v) = %q, want %q", c.results, c.aborted, got, c.want)
		}
	}
}
