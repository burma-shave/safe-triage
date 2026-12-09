package executor

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/burma-shave/safe-issue-triage/internal/plan"
)

// RenderPlan returns the plan as shown for confirmation: the canonical form
// of exactly what was parsed, with invisible characters made visible.
func RenderPlan(p *plan.Plan) string {
	return Visible(plan.Format(p))
}

// Summary describes the plan in one line, e.g.
// "3 actions on acme/widget: 1 edit-body, 2 comment".
func Summary(p *plan.Plan) string {
	counts := map[string]int{}
	for _, a := range p.Actions {
		counts[a.Op.Type()]++
	}
	var parts []string
	for _, t := range plan.TypeNames() {
		if n := counts[t]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, t))
		}
	}
	return fmt.Sprintf("%d %s on %s: %s", len(p.Actions), plural(len(p.Actions), "action"), p.Repo, strings.Join(parts, ", "))
}

// Visible replaces characters that are invisible or could disguise text in
// a terminal (control, format such as bidi overrides and zero-width
// characters, and line/paragraph separators) with a visible <U+XXXX> form.
// Newlines and tabs are kept.
func Visible(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r != '\n' && r != '\t' && unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) {
			fmt.Fprintf(&b, "<U+%04X>", r)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Outcome summarizes a run in one line.
func Outcome(results []Result, aborted bool) string {
	if aborted {
		return "aborted"
	}
	ok, failed := 0, false
	for _, r := range results {
		ok += btoi(r.Status == Succeeded)
		failed = failed || r.Status == Failed
	}
	switch {
	case ok == len(results):
		return "succeeded"
	case failed:
		return fmt.Sprintf("failed (%d of %d %s succeeded)", ok, len(results), plural(len(results), "action"))
	default:
		return fmt.Sprintf("interrupted (%d of %d %s succeeded)", ok, len(results), plural(len(results), "action"))
	}
}

// RenderResult returns the result file for a run. planName is the plan file
// name recorded in the result.
func RenderResult(p *plan.Plan, planName string, at time.Time, results []Result, aborted bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Result: %s\n\n", p.Title)
	fmt.Fprintf(&b, "- repo: %s\n", p.Repo)
	fmt.Fprintf(&b, "- plan: %s\n", oneLine(planName))
	fmt.Fprintf(&b, "- executed-at: %s\n", at.UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "- outcome: %s\n", Outcome(results, aborted))
	for _, r := range results {
		fmt.Fprintf(&b, "\n## %s: %s #%d (%s)\n\n", r.Action.ID, r.Action.Op.Type(), r.Action.Issue, r.Action.IssueTitle)
		fmt.Fprintf(&b, "- status: %s\n", r.Status)
		for _, n := range r.Notes {
			fmt.Fprintf(&b, "- note: %s\n", oneLine(n))
		}
		if r.Error != "" {
			fmt.Fprintf(&b, "- error: %s\n", oneLine(r.Error))
		}
	}
	return b.String()
}

// ProgressLine describes one action's result for the terminal.
func ProgressLine(r Result) string {
	line := fmt.Sprintf("%s: %s #%d (%s) ... %s", r.Action.ID, r.Action.Op.Type(), r.Action.Issue, r.Action.IssueTitle, r.Status)
	for _, n := range r.Notes {
		line += " (" + n + ")"
	}
	if r.Error != "" {
		line += ": " + r.Error
	}
	return oneLine(line)
}

func oneLine(s string) string {
	return Visible(strings.Join(strings.Fields(s), " "))
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}
