// Command triage-mcp is a stdio MCP server that helps an agent write triage
// plans. It holds no credentials and never contacts GitHub: the agent reads
// issues with its own read-only `gh`, writes the plan file with its own file
// tools, and uses this server for the format reference and validation.
//
// Usage (Claude Code):
//
//	claude mcp add triage -- triage-mcp
package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/burma-shave/safe-issue-triage/internal/plan"
)

const (
	formatURI    = "triage://plan-format"
	maxPlanBytes = 1 << 20
)

const instructions = `Helps you write GitHub issue triage plans. You can propose changes to issues (edit title/description, comment, close/reopen, labels, assignees, milestone) but cannot make them: a human reviews your plan and runs it with a separate privileged tool.

Workflow:
1. Call plan_format once to learn the plan format.
2. Investigate issues with the gh CLI (read-only).
3. Write the plan as a Markdown file (e.g. plan.md) with your file tools.
4. Call check_plan after every edit and fix all reported problems.
5. Tell the user the plan is ready; they review it, give feedback, and execute it with triage-exec.`

func main() {
	if len(os.Args) > 1 {
		fmt.Fprintln(os.Stderr, "usage: triage-mcp (stdio MCP server; takes no arguments)")
		os.Exit(2)
	}
	if err := newServer().Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		log.Fatal(err)
	}
}

func newServer() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "triage", Version: "0.1.0"}, &mcp.ServerOptions{
		Instructions: instructions,
	})

	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: new(bool)}

	mcp.AddTool(s, &mcp.Tool{
		Name:        "plan_format",
		Description: "Returns the triage plan format: structure, action types, guidance, and an example. Read this before writing a plan.",
		Annotations: readOnly,
	}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		return textResult(plan.Reference, false), nil, nil
	})

	s.AddResource(&mcp.Resource{
		URI:         formatURI,
		Name:        "plan-format",
		Title:       "Triage plan format",
		Description: "The triage plan format: structure, action types, guidance, and an example.",
		MIMEType:    "text/markdown",
	}, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{
			{URI: formatURI, MIMEType: "text/markdown", Text: plan.Reference},
		}}, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "check_plan",
		Description: "Validates a triage plan file with the exact parser the executor uses. " +
			"Returns every problem with its line number, or a summary of the actions if the plan is valid. " +
			"Call after every edit to the plan.",
		Annotations: readOnly,
	}, func(_ context.Context, _ *mcp.CallToolRequest, in checkPlanInput) (*mcp.CallToolResult, any, error) {
		text, invalid := checkPlan(in.Path)
		return textResult(text, invalid), nil, nil
	})

	return s
}

type checkPlanInput struct {
	Path string `json:"path" jsonschema:"path to the plan file; absolute, or relative to the server's working directory"`
}

// checkPlan returns a report for the plan at path, and whether it is invalid.
func checkPlan(path string) (string, bool) {
	if path == "" {
		return "path is required", true
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err.Error(), true
	}
	f, err := os.Open(abs)
	if err != nil {
		return err.Error(), true
	}
	defer f.Close()
	src, err := io.ReadAll(io.LimitReader(f, maxPlanBytes+1))
	if err != nil {
		return err.Error(), true
	}
	if len(src) > maxPlanBytes {
		return fmt.Sprintf("%s is larger than %d bytes; split it into smaller plans", abs, maxPlanBytes), true
	}

	p, err := plan.Parse(src)
	if err != nil {
		n := 1
		if errs, ok := err.(plan.Errors); ok {
			n = len(errs)
		}
		return fmt.Sprintf("%s is INVALID (%d %s):\n%s", abs, n, plural(n, "problem"), err), true
	}
	return describe(abs, p), false
}

func describe(path string, p *plan.Plan) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s is valid: %q, %d %s on %s.\n\n",
		path, p.Title, len(p.Actions), plural(len(p.Actions), "action"), p.Repo)
	for _, a := range p.Actions {
		fmt.Fprintf(&b, "- %s: %s #%d — %s\n", a.ID, a.Op.Type(), a.Issue, a.Why)
	}
	b.WriteString("\nThe user executes the whole plan with triage-exec; every action above will run, in this order.")
	return b.String()
}

func textResult(text string, isError bool) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}, IsError: isError}
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}
