// Package plan parses and formats triage plans: a strict subset of Markdown
// describing changes to GitHub issues. See DESIGN.md for the format.
//
// The same parser is used by the agent-side MCP server (to validate plans)
// and by the privileged executor (to decide what to execute), so anything
// Parse accepts is exactly what will run.
package plan

import (
	"fmt"
	"strings"
)

// FormatVersion is the plan format version this package reads and writes.
const FormatVersion = 1

// Plan is a parsed, validated plan.
type Plan struct {
	Title   string
	Repo    string // "owner/name"
	Summary string // optional; display only
	Notes   []string
	Actions []Action
}

// Action is one change to one issue.
type Action struct {
	ID    string
	Issue int
	// IssueTitle is the issue's title as written in the plan, for context
	// when reviewing. Display only; not checked against GitHub.
	IssueTitle string
	Why        string // rationale; display only
	Notes      []string
	Op         Op
}

// Op is the type-specific part of an action. The concrete types are the
// structs in ops.go; callers type-switch on them.
type Op interface {
	// Type returns the action type name as written in the plan, e.g. "close".
	Type() string
	// fields returns the type-specific fields in canonical order.
	fields() []kv
	// text returns the body/comment text, if the type has one.
	text() (string, bool)
}

type kv struct{ key, value string }

// Error is a problem found while parsing, located by 1-based line number.
// Line is 0 for problems that apply to the whole file.
type Error struct {
	Line int
	Msg  string
}

func (e Error) Error() string {
	if e.Line == 0 {
		return e.Msg
	}
	return fmt.Sprintf("line %d: %s", e.Line, e.Msg)
}

// Errors is the error type returned by Parse: every problem found, in line
// order.
type Errors []Error

func (es Errors) Error() string {
	msgs := make([]string, len(es))
	for i, e := range es {
		msgs[i] = e.Error()
	}
	return strings.Join(msgs, "\n")
}
