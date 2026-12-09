package plan

import (
	"fmt"
	"strings"
)

// Format renders a plan in canonical form. For any plan returned by Parse,
// Parse(Format(p)) yields an identical plan.
func Format(p *Plan) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Plan: %s\n\n", p.Title)
	fmt.Fprintf(&b, "- repo: %s\n", p.Repo)
	fmt.Fprintf(&b, "- format: %d\n", FormatVersion)
	if p.Summary != "" {
		fmt.Fprintf(&b, "- summary: %s\n", p.Summary)
	}
	for _, n := range p.Notes {
		fmt.Fprintf(&b, "- note: %s\n", n)
	}
	for _, a := range p.Actions {
		b.WriteString("\n")
		b.WriteString(FormatAction(a))
	}
	return b.String()
}

// FormatAction renders a single action in canonical form.
func FormatAction(a Action) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## %s: %s #%d (%s)\n\n", a.ID, a.Op.Type(), a.Issue, a.IssueTitle)
	fmt.Fprintf(&b, "- why: %s\n", a.Why)
	for _, n := range a.Notes {
		fmt.Fprintf(&b, "- note: %s\n", n)
	}
	for _, f := range a.Op.fields() {
		fmt.Fprintf(&b, "- %s: %s\n", f.key, f.value)
	}
	if text, ok := a.Op.text(); ok {
		b.WriteString("\n")
		for _, line := range strings.Split(text, "\n") {
			if line == "" {
				b.WriteString(">\n")
			} else {
				fmt.Fprintf(&b, "> %s\n", line)
			}
		}
	}
	return b.String()
}
