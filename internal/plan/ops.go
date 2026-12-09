package plan

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Action types. Each has a spec (below) describing its fields and how to
// build it, and a struct implementing Op.

type EditTitle struct{ Title string }
type EditBody struct{ Body string }
type Comment struct{ Body string }
type Close struct{ Reason string } // "completed" or "not_planned"
type Reopen struct{}
type AddLabels struct{ Labels []string }
type RemoveLabels struct{ Labels []string }
type AddAssignees struct{ Assignees []string }
type RemoveAssignees struct{ Assignees []string }
type SetMilestone struct{ Milestone int } // 0 clears the milestone

func (EditTitle) Type() string       { return "edit-title" }
func (EditBody) Type() string        { return "edit-body" }
func (Comment) Type() string         { return "comment" }
func (Close) Type() string           { return "close" }
func (Reopen) Type() string          { return "reopen" }
func (AddLabels) Type() string       { return "add-labels" }
func (RemoveLabels) Type() string    { return "remove-labels" }
func (AddAssignees) Type() string    { return "add-assignees" }
func (RemoveAssignees) Type() string { return "remove-assignees" }
func (SetMilestone) Type() string    { return "set-milestone" }

func (o EditTitle) fields() []kv       { return []kv{{"title", o.Title}} }
func (EditBody) fields() []kv          { return nil }
func (Comment) fields() []kv           { return nil }
func (o Close) fields() []kv           { return []kv{{"reason", o.Reason}} }
func (Reopen) fields() []kv            { return nil }
func (o AddLabels) fields() []kv       { return repeated("label", o.Labels) }
func (o RemoveLabels) fields() []kv    { return repeated("label", o.Labels) }
func (o AddAssignees) fields() []kv    { return repeated("assignee", o.Assignees) }
func (o RemoveAssignees) fields() []kv { return repeated("assignee", o.Assignees) }
func (o SetMilestone) fields() []kv {
	if o.Milestone == 0 {
		return []kv{{"milestone", "none"}}
	}
	return []kv{{"milestone", strconv.Itoa(o.Milestone)}}
}

func (EditTitle) text() (string, bool)       { return "", false }
func (o EditBody) text() (string, bool)      { return o.Body, true }
func (o Comment) text() (string, bool)       { return o.Body, true }
func (Close) text() (string, bool)           { return "", false }
func (Reopen) text() (string, bool)          { return "", false }
func (AddLabels) text() (string, bool)       { return "", false }
func (RemoveLabels) text() (string, bool)    { return "", false }
func (AddAssignees) text() (string, bool)    { return "", false }
func (RemoveAssignees) text() (string, bool) { return "", false }
func (SetMilestone) text() (string, bool)    { return "", false }

func repeated(key string, values []string) []kv {
	out := make([]kv, len(values))
	for i, v := range values {
		out[i] = kv{key, v}
	}
	return out
}

// spec describes an action type: which fields it takes beyond the common
// "why" and "note", whether it requires a body, and how to build its Op.
// build reports problems through p and may return a partially filled Op;
// it is discarded if any error was reported.
type spec struct {
	keys  []string
	body  bool
	build func(p *parser, s *section) Op
}

var specs map[string]spec

func init() {
	specs = map[string]spec{
		"edit-title": {keys: []string{"title"}, build: func(p *parser, s *section) Op {
			f, _ := p.one(s, "title")
			return EditTitle{Title: f.value}
		}},
		"edit-body": {body: true, build: func(p *parser, s *section) Op {
			return EditBody{Body: s.text()}
		}},
		"comment": {body: true, build: func(p *parser, s *section) Op {
			if s.bodyLine != 0 && strings.TrimSpace(s.text()) == "" {
				p.errorf(s.bodyLine, "comment text must not be empty")
			}
			return Comment{Body: s.text()}
		}},
		"close": {keys: []string{"reason"}, build: func(p *parser, s *section) Op {
			f, ok := p.one(s, "reason")
			if ok && f.value != "completed" && f.value != "not_planned" {
				p.errorf(f.line, `close reason must be "completed" or "not_planned", got %q`, f.value)
			}
			return Close{Reason: f.value}
		}},
		"reopen": {build: func(p *parser, s *section) Op {
			return Reopen{}
		}},
		"add-labels": {keys: []string{"label"}, build: func(p *parser, s *section) Op {
			return AddLabels{Labels: p.labels(s)}
		}},
		"remove-labels": {keys: []string{"label"}, build: func(p *parser, s *section) Op {
			return RemoveLabels{Labels: p.labels(s)}
		}},
		"add-assignees": {keys: []string{"assignee"}, build: func(p *parser, s *section) Op {
			return AddAssignees{Assignees: p.assignees(s)}
		}},
		"remove-assignees": {keys: []string{"assignee"}, build: func(p *parser, s *section) Op {
			return RemoveAssignees{Assignees: p.assignees(s)}
		}},
		"set-milestone": {keys: []string{"milestone"}, build: func(p *parser, s *section) Op {
			f, ok := p.one(s, "milestone")
			if !ok || f.value == "none" {
				return SetMilestone{}
			}
			n, err := strconv.Atoi(f.value)
			if err != nil || n <= 0 || len(f.value) > 10 {
				p.errorf(f.line, `milestone must be a milestone number or "none", got %q`, f.value)
			}
			return SetMilestone{Milestone: n}
		}},
	}
}

func (p *parser) labels(s *section) []string {
	var out []string
	for _, f := range p.many(s, "label") {
		// Label names end up in a URL path when removing labels; "." and
		// ".." would change which endpoint is hit.
		if f.value == "." || f.value == ".." {
			p.errorf(f.line, "invalid label name %q", f.value)
		}
		out = append(out, f.value)
	}
	return out
}

var assigneeRe = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?$`)

func (p *parser) assignees(s *section) []string {
	var out []string
	for _, f := range p.many(s, "assignee") {
		if !assigneeRe.MatchString(f.value) {
			p.errorf(f.line, "invalid GitHub username %q", f.value)
		}
		out = append(out, f.value)
	}
	return out
}

// TypeNames returns the supported action types, in a stable order.
func TypeNames() []string {
	return []string{
		"edit-title", "edit-body", "comment", "close", "reopen",
		"add-labels", "remove-labels", "add-assignees", "remove-assignees",
		"set-milestone",
	}
}

func init() {
	// Keep TypeNames and specs in sync.
	if len(TypeNames()) != len(specs) {
		panic(fmt.Sprintf("plan: TypeNames has %d entries, specs has %d", len(TypeNames()), len(specs)))
	}
	for _, t := range TypeNames() {
		if _, ok := specs[t]; !ok {
			panic("plan: no spec for action type " + t)
		}
	}
}
