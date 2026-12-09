package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testPlan = `# Plan: Tidy

- repo: acme/widget
- format: 1

## a1: close #1 (T)
- why: stale
- reason: not_planned

## a2: comment #1 (T)
- why: explain

> Closing as stale.
`

type harness struct {
	cfg        config
	stdout     *bytes.Buffer
	stderr     *bytes.Buffer
	requests   *atomic.Int32
	auth       *atomic.Value // last Authorization header
	planPath   string
	resultPath string
}

func newHarness(t *testing.T, planSrc, answer string, status int) *harness {
	t.Helper()
	var requests atomic.Int32
	var auth atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		auth.Store(r.Header.Get("Authorization"))
		w.WriteHeader(status)
		w.Write([]byte("{}"))
	}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	planPath := filepath.Join(dir, "plan.md")
	if err := os.WriteFile(planPath, []byte(planSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	h := &harness{
		stdout:     &bytes.Buffer{},
		stderr:     &bytes.Buffer{},
		requests:   &requests,
		auth:       &auth,
		planPath:   planPath,
		resultPath: filepath.Join(dir, "plan.result.md"),
	}
	h.cfg = config{
		args:     []string{planPath},
		envToken: "test-token",
		ghToken: func() (string, error) {
			t.Error("gh should not be consulted when TRIAGE_GITHUB_TOKEN is set")
			return "", errors.New("unexpected")
		},
		baseURL:     srv.URL,
		interactive: true,
		stdin:       strings.NewReader(answer),
		stdout:      h.stdout,
		stderr:      h.stderr,
		now:         func() time.Time { return time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC) },
	}
	return h
}

func (h *harness) result(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(h.resultPath)
	if err != nil {
		t.Fatalf("reading result file: %v", err)
	}
	return string(b)
}

func (h *harness) noResult(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(h.resultPath); !os.IsNotExist(err) {
		t.Errorf("result file should not exist (err=%v)", err)
	}
}

func TestConfirmedRun(t *testing.T) {
	h := newHarness(t, testPlan, "acme/widget\n", 200)
	if code := run(context.Background(), h.cfg); code != exitOK {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, h.stdout, h.stderr)
	}
	if n := h.requests.Load(); n != 2 {
		t.Errorf("made %d requests, want 2", n)
	}
	out := h.stdout.String()
	for _, want := range []string{"## a1: close #1 (T)", "> Closing as stale.", "2 actions on acme/widget: 1 comment, 1 close", "a2: comment #1 (T) ... succeeded", "Outcome: succeeded"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout missing %q:\n%s", want, out)
		}
	}
	if res := h.result(t); !strings.Contains(res, "- outcome: succeeded") || !strings.Contains(res, "- plan: plan.md") {
		t.Errorf("result file:\n%s", res)
	}
}

func TestTokenSources(t *testing.T) {
	t.Run("env", func(t *testing.T) {
		h := newHarness(t, testPlan, "acme/widget\n", 200)
		if code := run(context.Background(), h.cfg); code != exitOK {
			t.Fatalf("exit %d: %s", code, h.stderr)
		}
		if got := h.auth.Load(); got != "Bearer test-token" {
			t.Errorf("Authorization = %v", got)
		}
		if !strings.Contains(h.stdout.String(), "Token: TRIAGE_GITHUB_TOKEN\n") {
			t.Errorf("token source not shown:\n%s", h.stdout)
		}
	})
	t.Run("gh", func(t *testing.T) {
		h := newHarness(t, testPlan, "acme/widget\n", 200)
		h.cfg.envToken = ""
		h.cfg.ghToken = func() (string, error) { return "gh-token", nil }
		if code := run(context.Background(), h.cfg); code != exitOK {
			t.Fatalf("exit %d: %s", code, h.stderr)
		}
		if got := h.auth.Load(); got != "Bearer gh-token" {
			t.Errorf("Authorization = %v", got)
		}
		if !strings.Contains(h.stdout.String(), "Token: gh auth token (github.com)\n") {
			t.Errorf("token source not shown:\n%s", h.stdout)
		}
	})
}

func TestWrongAnswerAborts(t *testing.T) {
	for name, answer := range map[string]string{"yes": "yes\n", "eof": "", "other repo": "acme/other\n"} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, testPlan, answer, 200)
			if code := run(context.Background(), h.cfg); code != exitFailed {
				t.Errorf("exit %d, want %d", code, exitFailed)
			}
			if n := h.requests.Load(); n != 0 {
				t.Errorf("made %d requests after abort", n)
			}
			res := h.result(t)
			if !strings.Contains(res, "- outcome: aborted") || strings.Count(res, "- status: not-run") != 2 {
				t.Errorf("result file:\n%s", res)
			}
		})
	}
}

func TestInterruptAtPromptAborts(t *testing.T) {
	h := newHarness(t, testPlan, "", 200)
	r, w, _ := os.Pipe() // never written: the prompt blocks until cancelled
	defer w.Close()
	h.cfg.stdin = r
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	if code := run(ctx, h.cfg); code != exitFailed {
		t.Errorf("exit %d", code)
	}
	if h.requests.Load() != 0 || !strings.Contains(h.result(t), "- outcome: aborted") {
		t.Errorf("expected aborted run with no requests")
	}
}

func TestFailureExitCode(t *testing.T) {
	h := newHarness(t, testPlan, "acme/widget\n", 500)
	if code := run(context.Background(), h.cfg); code != exitFailed {
		t.Errorf("exit %d", code)
	}
	if n := h.requests.Load(); n != 1 {
		t.Errorf("made %d requests, want 1 (stop at first failure)", n)
	}
	if res := h.result(t); !strings.Contains(res, "- outcome: failed (0 of 2 actions succeeded)") {
		t.Errorf("result file:\n%s", res)
	}
}

func TestRefusesToStart(t *testing.T) {
	cases := map[string]struct {
		mutate func(*harness)
		stderr string
	}{
		"non-interactive": {func(h *harness) { h.cfg.interactive = false }, "must be run from a terminal"},
		"no token": {func(h *harness) {
			h.cfg.envToken = ""
			h.cfg.ghToken = func() (string, error) { return "", errors.New("exit status 1: not logged in") }
		}, "no GitHub token: TRIAGE_GITHUB_TOKEN is not set and `gh auth token` failed (exit status 1: not logged in)"},
		"no args":      {func(h *harness) { h.cfg.args = nil }, "usage:"},
		"flag":         {func(h *harness) { h.cfg.args = []string{"-y"} }, "usage:"},
		"missing file": {func(h *harness) { h.cfg.args = []string{h.planPath + ".nope"} }, "no such file"},
		"invalid plan": {func(h *harness) {
			os.WriteFile(h.planPath, []byte(strings.Replace(testPlan, "not_planned", "wontfix", 1)), 0o644)
		}, "line 8: close reason"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, testPlan, "acme/widget\n", 200)
			c.mutate(h)
			if code := run(context.Background(), h.cfg); code != exitUsage {
				t.Errorf("exit %d, want %d", code, exitUsage)
			}
			if !strings.Contains(h.stderr.String(), c.stderr) {
				t.Errorf("stderr %q does not contain %q", h.stderr, c.stderr)
			}
			if h.requests.Load() != 0 {
				t.Errorf("made requests")
			}
			if h.stdout.Len() != 0 {
				t.Errorf("printed plan before refusing:\n%s", h.stdout)
			}
			h.noResult(t)
		})
	}
}

func TestResultPathFor(t *testing.T) {
	for in, want := range map[string]string{
		"plan.md":          "plan.result.md",
		"dir/x.md":         "dir/x.result.md",
		"noext":            "noext.result.md",
		"weird.md.md":      "weird.md.result.md",
		"plans/2026/a.txt": "plans/2026/a.txt.result.md",
	} {
		if got := resultPathFor(in); got != want {
			t.Errorf("resultPathFor(%q) = %q, want %q", in, got, want)
		}
	}
}
