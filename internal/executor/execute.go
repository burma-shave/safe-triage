package executor

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/burma-shave/safe-issue-triage/internal/plan"
)

// Status is the outcome of one action.
type Status string

const (
	Succeeded Status = "succeeded"
	Failed    Status = "failed"
	NotRun    Status = "not-run"
)

// Result is the outcome of one action.
type Result struct {
	Action plan.Action
	Status Status
	Error  string   // set when Status is Failed
	Notes  []string // informational, e.g. a label that was already absent
}

// NotRunResults returns a NotRun result for every action in p.
func NotRunResults(p *plan.Plan) []Result {
	results := make([]Result, len(p.Actions))
	for i, a := range p.Actions {
		results[i] = Result{Action: a, Status: NotRun}
	}
	return results
}

// Execute performs every action of p in order, stopping at the first failure
// or when ctx is cancelled. It returns one Result per action. progress, if
// not nil, is called after each attempted action.
func Execute(ctx context.Context, c *Client, p *plan.Plan, progress func(Result)) []Result {
	results := NotRunResults(p)
	for i := range results {
		if ctx.Err() != nil {
			break
		}
		r := &results[i]
		notes, err := c.apply(ctx, p.Repo, r.Action)
		r.Notes = notes
		if err != nil {
			r.Status, r.Error = Failed, err.Error()
		} else {
			r.Status = Succeeded
		}
		if progress != nil {
			progress(*r)
		}
		if err != nil {
			break
		}
	}
	return results
}

// apply performs one action. This switch is the complete mapping from plan
// actions to GitHub API calls.
func (c *Client) apply(ctx context.Context, repo string, a plan.Action) (notes []string, err error) {
	issue := issuePath(repo, a.Issue)
	patch := func(fields map[string]any) error {
		return c.do(ctx, http.MethodPatch, issue, fields, nil)
	}

	switch op := a.Op.(type) {
	case plan.EditTitle:
		return nil, patch(map[string]any{"title": op.Title})

	case plan.EditBody:
		return nil, patch(map[string]any{"body": op.Body})

	case plan.Comment:
		return nil, c.do(ctx, http.MethodPost, issue+"/comments", map[string]any{"body": op.Body}, nil)

	case plan.Close:
		return nil, patch(map[string]any{"state": "closed", "state_reason": op.Reason})

	case plan.Reopen:
		return nil, patch(map[string]any{"state": "open"})

	case plan.AddLabels:
		return nil, c.do(ctx, http.MethodPost, issue+"/labels", map[string]any{"labels": op.Labels}, nil)

	case plan.RemoveLabels:
		for _, l := range op.Labels {
			err := c.do(ctx, http.MethodDelete, issue+"/labels/"+url.PathEscape(l), nil, nil)
			// GitHub answers 404 "Label does not exist" when the label is not
			// on the issue. Any other 404 (e.g. no such issue) is a failure.
			var apiErr *APIError
			if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound && apiErr.Message == "Label does not exist" {
				notes = append(notes, fmt.Sprintf("label %q was not on the issue", l))
				continue
			}
			if err != nil {
				return notes, fmt.Errorf("removing label %q: %w", l, err)
			}
		}
		return notes, nil

	case plan.AddAssignees:
		var out struct {
			Assignees []struct {
				Login string `json:"login"`
			} `json:"assignees"`
		}
		if err := c.do(ctx, http.MethodPost, issue+"/assignees", map[string]any{"assignees": op.Assignees}, &out); err != nil {
			return nil, err
		}
		// GitHub silently skips users who cannot be assigned, so check.
		var missing []string
		for _, want := range op.Assignees {
			found := false
			for _, got := range out.Assignees {
				found = found || strings.EqualFold(got.Login, want)
			}
			if !found {
				missing = append(missing, want)
			}
		}
		if len(missing) > 0 {
			return nil, fmt.Errorf("GitHub did not assign %s (they may lack access to the repository)", strings.Join(missing, ", "))
		}
		return nil, nil

	case plan.RemoveAssignees:
		return nil, c.do(ctx, http.MethodDelete, issue+"/assignees", map[string]any{"assignees": op.Assignees}, nil)

	case plan.SetMilestone:
		var m any // JSON null clears the milestone
		if op.Milestone != 0 {
			m = op.Milestone
		}
		return nil, patch(map[string]any{"milestone": m})

	default:
		return nil, fmt.Errorf("unsupported action type %q", a.Op.Type())
	}
}
