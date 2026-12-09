# safe-issue-triage — Design

## Overview

An AI agent triages GitHub issues but cannot modify them. It writes a **plan**:
a human-readable Markdown file describing changes (edit descriptions, close,
label, comment, …). A human iterates on the plan with the agent, then runs a
separate **privileged executor** that shows the plan, asks for explicit
confirmation, and deterministically executes the entire plan with a write
token the agent never has access to.

### Goals

- The agent can propose any supported issue change but can never perform one.
- Execution is deterministic: a fixed mapping from typed actions to GitHub API
  calls. No LLM in the execution path.
- The plan is readable and editable by humans, both raw and rendered.
- The privileged component is small enough to audit in one sitting.

### Non-goals (for now)

- Web UI for reviewing plans.
- Per-action approval inside the executor (the plan is executed as a whole).
- Drift detection, preconditions, or diffing against live issue state.
- Multi-repo plans.

## Trust model

```
┌──────────────── Agent zone (untrusted) ─────────────────┐      ┌──── Privileged zone ─────┐
│                                                         │      │                          │
│  Agent ── gh (read-only token) ──▶ GitHub               │      │  triage-exec             │
│    │                                                    │      │  • parse plan            │
│    ├─ writes ──▶ plan.md ◀── human reads/edits ─────────┼─────▶│  • print every action    │
│    │                                                    │      │  • human confirms        │
│    └─ MCP ──▶ triage-mcp  (format docs, validation)     │      │  • execute all, in order │
│                                                         │      │  • write token           │
└─────────────────────────────────────────────────────────┘      └──────────────────────────┘
```

- **Everything in the agent zone is untrusted**, including the plan file. The
  agent may write anything into it, and issue content the agent reads may
  contain prompt injection.
- **The security boundary is `triage-exec` plus the write token.** The token
  must live where the agent cannot read it (separate OS user, container,
  keychain entry, etc.). The agent may be able to run `triage-exec`, but
  without the token it can do nothing.
- **The authoritative review is the executor's own output.** Reviewing
  `plan.md` in an editor or a Markdown preview is part of iterating with the
  agent; what you confirm is what `triage-exec` prints, because that is exactly
  what it parsed and will execute.
- `triage-exec` refuses to run unless stdin and stdout are a terminal, so
  confirmation cannot be piped in.

## Components

```
cmd/triage-mcp/    stdio MCP server for the agent. Holds no credentials.
cmd/triage-exec/   privileged executor. Holds the write token.
internal/plan/     strict plan parser + action types, shared by both.
```

Single Go module; both binaries are static and ship together in one release
(or `go install`).

### triage-mcp

Helps the agent produce valid plans. It does not read from or write to
GitHub; the agent uses `gh` with its own read-only token for that, and its own
file tools to write `plan.md`.

| MCP surface | Description |
|---|---|
| server instructions | The workflow: learn the format, investigate with `gh`, write the plan, `check_plan` after every edit, hand off to the user. |
| `plan_format` (tool, and resource `triage://plan-format`) | `internal/plan/reference.md`: structure, action types, guidance, and an example. Tests keep it in sync with the parser. |
| `check_plan(path)` | Parses with the same parser `triage-exec` uses. Returns every error with its line number (as a tool error), or a summary of the actions that will run. Plans over 1 MiB are rejected. |

Both tools are annotated read-only. `path` is resolved against the server's
working directory.

Dependencies: the official MCP Go SDK (`github.com/modelcontextprotocol/go-sdk`).
Only this binary links it; `triage-exec` remains standard-library only.

Install: `claude mcp add triage -- triage-mcp`. May later be packaged as a
Claude Code plugin bundling the server with a short triage skill.

### triage-exec

```
triage-exec plan.md
```

0. **Check** that stdin/stdout are terminals and that a token is available
   (see below); otherwise exit before reading the plan.
1. **Parse** `plan.md` strictly. Any error aborts before anything is shown.
2. **Print** the plan in canonical form (`plan.Format` of exactly what was
   parsed): every action's id, type, issue, fields, `why`, and full body
   text. The parser already rejects control characters; as a second layer,
   invisible characters (control, format such as bidi overrides and
   zero-width characters, line/paragraph separators) are shown as
   `<U+XXXX>`.
3. **Confirm**: the user types the repository name (`owner/name`) to proceed.
   Anything else, end of input, or Ctrl-C aborts.
4. **Execute** actions in file order. Stop on the first failed API call, or
   after the current call on Ctrl-C.
5. **Report**: print each action's result as it runs, and write a result file
   next to the plan (see [Result file](#result-file)), whether the run
   succeeded or not.

Exit codes: `0` all actions succeeded; `1` aborted, failed, or interrupted;
`2` nothing attempted (usage, missing token, not a terminal, invalid plan).

API details worth knowing:
- `remove-labels`: GitHub's 404 `Label does not exist` (label not on the
  issue) is recorded as a note, not a failure. Any other 404 fails.
- `add-assignees`: GitHub silently skips users who cannot be assigned, so
  the executor checks the response and fails if any requested assignee is
  missing.

Dependencies: Go standard library only. It makes a handful of hand-written
REST calls; no GitHub client library.

Token: `TRIAGE_GITHUB_TOKEN` if set; otherwise the gh CLI's stored login for
github.com (`gh auth token --hostname github.com`), run with `GH_TOKEN` and
`GITHUB_TOKEN` removed from its environment so that gh returns the stored
login rather than an environment token (likely the agent's read-only one).
The confirmation screen shows which source is in use.

Whichever is used must be out of the agent's reach (see
[Trust model](#trust-model)). An agent running as the same OS user can
usually use the same gh login, keychain entries, and files; isolate it
(sandbox, container, separate user), or use `TRIAGE_GITHUB_TOKEN` sourced from
something that requires interactive unlock.

### Partial failure

Execution stops at the first failed action. There is no automatic resume.
The result file records which actions succeeded, which failed (with GitHub's
error), and which did not run. The user feeds it back to the agent, which
revises the plan (dropping completed actions, fixing the failed one), and the
user runs `triage-exec` again. All actions except `comment` are safe to
repeat.

## Plan format

A plan is a strict subset of Markdown. It renders sensibly in any CommonMark
viewer and is parsed line by line. Any line that does not fit the grammar is
an error.

### Example

````markdown
# Plan: Clarify crash report for #482

- repo: acme/widget
- format: 1
- summary: Rewrite #482 into the bug template; label and acknowledge.

## a1: edit-body #482 (widget sync crashes)

- why: Original body is a one-line "it crashes"; repro steps and version info are in comments 2 and 5.

> ## Description
>
> `widget sync` panics when the config file contains an empty `[remotes]` table.
>
> ## Steps to reproduce
>
> 1. Create `~/.widget/config.toml`:
>    ```toml
>    [remotes]
>    ```
> 2. Run `widget sync`
>
> ## Actual
>
> ```
> panic: runtime error: index out of range [0] with length 0
> ```
>
> ## Environment
>
> - widget v2.4.1
> - macOS 15.2, also reproduced on Ubuntu 24.04 (comment 5)

## a2: add-labels #482 (widget sync crashes)

- why: Confirmed crash with a reliable repro.
- label: bug
- label: crash

## a3: comment #482 (widget sync crashes)

- why: Let the reporter know it's been triaged.

> Thanks for the report! I've consolidated the repro steps from the
> comments into the description above.
````

### Grammar

Input is UTF-8. CRLF is normalized to LF. Trailing whitespace is trimmed on
every line that is not a body line.

Each line is exactly one of:

| Line kind | Pattern | Where |
|---|---|---|
| Plan heading | `# Plan: <title>` | First non-blank line; exactly once |
| Action heading | `## <id>: <type> #<issue> (<issue title>)` | Starts an action |
| Field | `- <key>: <value>` | Header or action |
| Body line | `>` or `> <text>` | Action only |
| Blank | empty | Anywhere |

- `<id>`: `[a-z0-9][a-z0-9-]*`, unique within the plan.
- `<type>`: one of the action types below.
- `<issue>`: positive integer, an issue in the plan's repo.
- `<issue title>`: the issue's title, for context when reviewing. Required,
  non-empty, may contain parentheses. Display only: it is not checked against
  GitHub, and `triage-exec` says so on the confirmation screen.
- `<key>`: `[a-z][a-z-]*`, must be allowed for the context (header or action
  type). `<value>` is the raw rest of the line, non-empty, never type-inferred.
- Within an action, all fields come before the body. The body is a single
  contiguous run of body lines; a second body block is an error.
- Body text: strip `>` and one following space if present, join lines with
  `\n`, no trailing newline. Everything else (Markdown, HTML, code blocks,
  `@mentions`) is passed to GitHub verbatim.

Anything else, including text outside these forms, HTML, `<!-- comments -->`,
or headings other than the above, is an error.

### Header fields

| Key | Required | Value |
|---|---|---|
| `repo` | yes | `owner/name` |
| `format` | yes | `1` |
| `summary` | no | One line; displayed, never executed |
| `note` | no, repeatable | Free text; displayed, never executed |

### Action types (format 1)

Every action requires `- why:` (one line, displayed, never executed) and may
have `- note:` (repeatable, displayed, never executed).

| Type | Fields | Body | GitHub REST call |
|---|---|---|---|
| `edit-title` | `title` | — | `PATCH /repos/{o}/{r}/issues/{n}` `{title}` |
| `edit-body` | — | required (new full body) | `PATCH …/issues/{n}` `{body}` |
| `comment` | — | required | `POST …/issues/{n}/comments` `{body}` |
| `close` | `reason`: `completed` \| `not_planned` | — | `PATCH …/issues/{n}` `{state: closed, state_reason}` |
| `reopen` | — | — | `PATCH …/issues/{n}` `{state: open}` |
| `add-labels` | `label` (repeatable, ≥1) | — | `POST …/issues/{n}/labels` `{labels}` |
| `remove-labels` | `label` (repeatable, ≥1) | — | `DELETE …/issues/{n}/labels/{name}` per label |
| `add-assignees` | `assignee` (repeatable, ≥1) | — | `POST …/issues/{n}/assignees` `{assignees}` |
| `remove-assignees` | `assignee` (repeatable, ≥1) | — | `DELETE …/issues/{n}/assignees` `{assignees}` |
| `set-milestone` | `milestone`: number \| `none` | — | `PATCH …/issues/{n}` `{milestone}` |

Notes:
- `edit-body` replaces the entire body. The executor shows the new body, not
  what it replaces.
- `add-labels` creates labels that do not yet exist in the repo (GitHub's
  behavior).
- `remove-labels`: a 404 because the label is not on the issue is logged as a
  no-op, not a failure.
- Actions are executed in file order. Multiple actions may target the same
  issue.

## Result file

`triage-exec plan.md` writes `plan.result.md` next to the plan (overwriting
any previous one). It uses the same Markdown style as plans so both humans and
the agent can read it, but it is output only: it is never parsed by either
binary.

```markdown
# Result: Clarify crash report for #482

- repo: acme/widget
- plan: plan.md
- executed-at: 2026-12-09T15:42:10Z
- outcome: failed (1 of 3 actions succeeded)

## a1: edit-body #482 (widget sync crashes)

- status: succeeded

## a2: add-assignees #482 (widget sync crashes)

- status: failed
- error: 422 Validation Failed: invalid assignee "jdoe"

## a3: comment #482 (widget sync crashes)

- status: not-run
```

`status` is one of `succeeded`, `failed`, `not-run`. An action may also have
`- note:` lines (e.g. a label that was already absent). `outcome` is
`succeeded`, `failed (…)`, `interrupted (…)` (Ctrl-C during execution), or
`aborted` (confirmation declined; all actions `not-run`). If the executor
exits before confirmation (exit code 2), no result file is written.

## Parser

A line classifier plus a small state machine (header → actions; within an
action: fields → body), followed by table-driven validation of each action
against its type's allowed/required/repeatable fields. Expected size: ~200
lines of Go plus tests.

The parser produces a typed `Plan` value. Both binaries use it; `triage-mcp`
reports its errors to the agent, `triage-exec` refuses to proceed on any.

The package also contains a serializer (`Plan` → Markdown) used for tests and
by `triage-mcp`'s format example.

## Testing

- Table-driven tests for each grammar rule and action type.
- Fuzzing (`go test -fuzz`): `parse → serialize → parse` must be stable, and
  the parser must never panic.
- A registry test ensuring every action type has a validator, a display
  renderer, and an executor.
- Executor tests against an `httptest` server asserting the exact requests
  made for a plan, and that nothing is sent when confirmation is declined or
  parsing fails.

## Future

- Web UI for reviewing plans and leaving per-action feedback for the agent.
- More action types: lock/unlock, issue types, sub-issues, transfer.
- Close as duplicate (`reason: duplicate` + target issue), once API support
  is confirmed.
- GitHub App authentication (bot attribution, short-lived tokens) as an
  alternative to a PAT.
- Claude Code plugin packaging (MCP server + triage skill).
