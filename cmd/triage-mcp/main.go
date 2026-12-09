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

	"github.com/burma-shave/safe-triage/internal/plan"
)

// version is the release version. It must match plugin/.claude-plugin/plugin.json
// and the @v<version> in plugin/.mcp.json (checked by TestPluginVersions).
const version = "0.1.0"

const (
	formatURI    = "triage://plan-format"
	maxPlanBytes = 1 << 20
)

const instructions = `Helps you write GitHub issue triage plans. You can propose changes to issues (edit title/description, comment, close/reopen, labels, assignees, milestone) but cannot make them: a human reviews your plan and runs it with a separate privileged tool.

Triage is a conversation with the user, not a batch job. Workflow:
1. Call plan_format once to learn the plan format.
2. Investigate the issues with the gh CLI (read-only).
3. Discuss the issues with the user a few at a time (about 3 to 5 per message). For each issue: summarise what you found in one or two lines, propose the actions you would take and why (or say it needs nothing), and ask about anything you are unsure of. Then stop and wait for the user's reply before continuing to the next issues.
4. Only add actions to the plan for issues the user has agreed to. Add them as you go, so the plan grows during the conversation. Write the plan as a Markdown file (e.g. plan.md) with your file tools, and call check_plan after every edit.
5. When all issues have been discussed, tell the user the plan is ready to review and execute with triage-exec.

If the user explicitly asks you to skip the discussion, write the whole plan directly instead.`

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
	s := mcp.NewServer(&mcp.Implementation{Name: "triage", Version: version}, &mcp.ServerOptions{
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
		fmt.Fprintf(&b, "- %s: %s #%d (%s) — %s\n", a.ID, a.Op.Type(), a.Issue, a.IssueTitle, a.Why)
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
