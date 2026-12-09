// Command triage-exec executes a triage plan against GitHub after explicit
// confirmation. It is the only component with write access to GitHub.
//
// Usage:
//
//	triage-exec plan.md
//
// The GitHub token is taken from TRIAGE_GITHUB_TOKEN if set, otherwise from
// the gh CLI's stored login (`gh auth token`).
//
// See DESIGN.md.
package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/burma-shave/safe-issue-triage/internal/executor"
	"github.com/burma-shave/safe-issue-triage/internal/plan"
)

const tokenEnv = "TRIAGE_GITHUB_TOKEN"

type config struct {
	args        []string
	envToken    string                 // value of TRIAGE_GITHUB_TOKEN
	ghToken     func() (string, error) // token from the gh CLI's stored login
	baseURL     string
	interactive bool // stdin and stdout are terminals
	stdin       io.Reader
	stdout      io.Writer
	stderr      io.Writer
	now         func() time.Time
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, config{
		args:        os.Args[1:],
		envToken:    os.Getenv(tokenEnv),
		ghToken:     ghAuthToken,
		baseURL:     executor.DefaultBaseURL,
		interactive: isTerminal(os.Stdin) && isTerminal(os.Stdout),
		stdin:       os.Stdin,
		stdout:      os.Stdout,
		stderr:      os.Stderr,
		now:         time.Now,
	}))
}

// Exit codes.
const (
	exitOK     = 0 // all actions succeeded
	exitFailed = 1 // aborted, failed, or interrupted
	exitUsage  = 2 // nothing was attempted: bad usage, environment, or plan
)

func run(ctx context.Context, cfg config) int {
	if len(cfg.args) != 1 || strings.HasPrefix(cfg.args[0], "-") {
		fmt.Fprintln(cfg.stderr, "usage: triage-exec <plan.md>")
		fmt.Fprintf(cfg.stderr, "The GitHub token is read from %s, or from `gh auth token` if that is not set.\n", tokenEnv)
		return exitUsage
	}
	planPath := cfg.args[0]
	if !cfg.interactive {
		fmt.Fprintln(cfg.stderr, "triage-exec: must be run from a terminal; confirmation cannot be piped in")
		return exitUsage
	}
	token, tokenSource, err := resolveToken(cfg)
	if err != nil {
		fmt.Fprintf(cfg.stderr, "triage-exec: %v\n", err)
		return exitUsage
	}

	src, err := os.ReadFile(planPath)
	if err != nil {
		fmt.Fprintf(cfg.stderr, "triage-exec: %v\n", err)
		return exitUsage
	}
	p, err := plan.Parse(src)
	if err != nil {
		fmt.Fprintf(cfg.stderr, "triage-exec: %s is not a valid plan:\n%s\n", planPath, executor.Visible(err.Error()))
		return exitUsage
	}

	fmt.Fprint(cfg.stdout, executor.RenderPlan(p))
	fmt.Fprintf(cfg.stdout, "\n────────\n%s\nIssue titles in headings are as written in the plan; they are not checked against GitHub.\nToken: %s\n\nType the repository name (%s) to execute ALL actions above, or anything else to abort: ",
		executor.Summary(p), tokenSource, p.Repo)

	resultPath := resultPathFor(planPath)
	answer, ok := readLine(ctx, cfg.stdin)
	if !ok || strings.TrimSpace(answer) != p.Repo {
		fmt.Fprintln(cfg.stdout, "\nAborted; nothing was executed.")
		writeResult(cfg, p, planPath, resultPath, executor.NotRunResults(p), true)
		return exitFailed
	}

	fmt.Fprintln(cfg.stdout)
	client := &executor.Client{BaseURL: cfg.baseURL, Token: token, HTTP: &http.Client{Timeout: 30 * time.Second}}
	results := executor.Execute(ctx, client, p, func(r executor.Result) {
		fmt.Fprintln(cfg.stdout, executor.ProgressLine(r))
	})

	outcome := executor.Outcome(results, false)
	fmt.Fprintf(cfg.stdout, "\nOutcome: %s\n", outcome)
	if !writeResult(cfg, p, planPath, resultPath, results, false) || outcome != "succeeded" {
		return exitFailed
	}
	return exitOK
}

// resolveToken returns the GitHub token and a description of where it came
// from: TRIAGE_GITHUB_TOKEN if set, otherwise the gh CLI's stored login.
func resolveToken(cfg config) (token, source string, err error) {
	if cfg.envToken != "" {
		return cfg.envToken, tokenEnv, nil
	}
	token, err = cfg.ghToken()
	if err != nil {
		return "", "", fmt.Errorf("no GitHub token: %s is not set and `gh auth token` failed (%v); log in with `gh auth login` or set %s", tokenEnv, err, tokenEnv)
	}
	return token, "gh auth token (github.com)", nil
}

// ghAuthToken returns the token from the gh CLI's stored login for
// github.com. GH_TOKEN and GITHUB_TOKEN are removed from gh's environment:
// gh would otherwise return them instead, and in a shell shared with the
// agent they are likely to hold the agent's read-only token.
func ghAuthToken() (string, error) {
	cmd := exec.Command("gh", "auth", "token", "--hostname", "github.com")
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GH_TOKEN=") && !strings.HasPrefix(kv, "GITHUB_TOKEN=") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", fmt.Errorf("%w: %s", err, msg)
		}
		return "", err
	}
	token := strings.TrimSpace(string(out))
	if token == "" {
		return "", fmt.Errorf("gh returned an empty token")
	}
	return token, nil
}

// readLine reads one line from r, giving up if ctx is cancelled (Ctrl-C).
func readLine(ctx context.Context, r io.Reader) (string, bool) {
	ch := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(r).ReadString('\n')
		ch <- line
	}()
	select {
	case line := <-ch:
		return line, true
	case <-ctx.Done():
		return "", false
	}
}

func writeResult(cfg config, p *plan.Plan, planPath, resultPath string, results []executor.Result, aborted bool) bool {
	out := executor.RenderResult(p, filepath.Base(planPath), cfg.now(), results, aborted)
	if err := os.WriteFile(resultPath, []byte(out), 0o644); err != nil {
		fmt.Fprintf(cfg.stderr, "triage-exec: writing result file: %v\n", err)
		return false
	}
	fmt.Fprintf(cfg.stdout, "Result written to %s\n", resultPath)
	return true
}

// resultPathFor returns the result file path for a plan: plan.md -> plan.result.md.
func resultPathFor(planPath string) string {
	return strings.TrimSuffix(planPath, ".md") + ".result.md"
}

func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}
