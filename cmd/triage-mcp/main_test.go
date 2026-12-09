package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/burma-shave/safe-issue-triage/internal/plan"
)

func connect(t *testing.T) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	if _, err := newServer().Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool %s: %v", name, err)
	}
	if len(res.Content) != 1 {
		t.Fatalf("got %d content items", len(res.Content))
	}
	return res.Content[0].(*mcp.TextContent).Text, res.IsError
}

func writePlan(t *testing.T, src string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "plan.md")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

const validPlan = `# Plan: Tidy

- repo: acme/widget
- format: 1

## a1: close #1 (T)
- why: stale for two years
- reason: not_planned
`

func TestInstructionsAndTools(t *testing.T) {
	cs := connect(t)
	instr := cs.InitializeResult().Instructions
	for _, want := range []string{"check_plan", "wait for the user's reply", "has agreed to"} {
		if !strings.Contains(instr, want) {
			t.Errorf("instructions do not mention %q", want)
		}
	}
	var names []string
	for tool, err := range cs.Tools(context.Background(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, tool.Name)
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Errorf("tool %s is not marked read-only", tool.Name)
		}
	}
	if strings.Join(names, ",") != "check_plan,plan_format" {
		t.Errorf("tools = %v", names)
	}
}

func TestPlanFormat(t *testing.T) {
	cs := connect(t)
	text, isErr := call(t, cs, "plan_format", map[string]any{})
	if isErr || text != plan.Reference {
		t.Errorf("plan_format returned isError=%v, %d bytes", isErr, len(text))
	}
	res, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: formatURI})
	if err != nil || len(res.Contents) != 1 || res.Contents[0].Text != plan.Reference {
		t.Errorf("resource: err=%v contents=%v", err, res)
	}
}

func TestCheckPlanValid(t *testing.T) {
	cs := connect(t)
	path := writePlan(t, validPlan)
	text, isErr := call(t, cs, "check_plan", map[string]any{"path": path})
	if isErr {
		t.Fatalf("unexpected error: %s", text)
	}
	for _, want := range []string{"is valid", `"Tidy"`, "1 action on acme/widget", "- a1: close #1 (T) — stale for two years"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
}

func TestCheckPlanInvalid(t *testing.T) {
	cs := connect(t)
	path := writePlan(t, strings.Replace(validPlan, "not_planned", "wontfix", 1)+"\nstray text\n")
	text, isErr := call(t, cs, "check_plan", map[string]any{"path": path})
	if !isErr {
		t.Fatalf("expected error result, got: %s", text)
	}
	for _, want := range []string{"INVALID (2 problems)", "line 8: close reason", "line 10: unexpected line"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
}

func TestCheckPlanFileProblems(t *testing.T) {
	cs := connect(t)
	big := writePlan(t, validPlan+strings.Repeat("\n", maxPlanBytes))
	cases := map[string]struct {
		path, want string
	}{
		"missing":   {filepath.Join(t.TempDir(), "nope.md"), "no such file"},
		"empty":     {"", "path is required"},
		"directory": {t.TempDir(), "is a directory"},
		"too large": {big, "larger than"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			text, isErr := call(t, cs, "check_plan", map[string]any{"path": c.path})
			if !isErr || !strings.Contains(text, c.want) {
				t.Errorf("isError=%v text=%q, want error containing %q", isErr, text, c.want)
			}
		})
	}
}
