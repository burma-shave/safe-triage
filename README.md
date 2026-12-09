# safe-triage

Let an AI agent triage GitHub issues without giving it write access.

The agent investigates issues with a **read-only** token and writes a **plan**:
a Markdown file listing changes such as editing descriptions, labelling,
commenting, and closing. You review the plan, iterate on it with the agent, and
then run `triage-exec`, which shows you exactly what it parsed, asks for
confirmation, and executes the whole plan with a **write token the agent never
has access to**.

```
 Agent zone (untrusted)                                Privileged (you)
 ─────────────────────────────────────────────         ─────────────────────────
 agent ── gh (read-only token) ──▶ GitHub
   │
   ├── writes ──▶ plan.md ◀── you review / edit ──────▶ triage-exec plan.md
   │                                                     shows plan → you confirm
   └── MCP ──▶ triage-mcp (format + validation)          → executes with write token
                                                         → writes plan.result.md
```

Two binaries:

| Binary | Runs as | Credentials | Purpose |
|---|---|---|---|
| `triage-mcp` | MCP server for the agent | none | Plan format reference and `check_plan` validation |
| `triage-exec` | you, in your terminal | write token | Show, confirm, and execute a plan |

See [DESIGN.md](DESIGN.md) for the full design and threat model.

## Requirements

- Go 1.25 or newer
- [`gh`](https://cli.github.com/) for the agent to read issues
- An MCP-capable agent, e.g. [Claude Code](https://claude.com/claude-code)

## Setup

### 1. Install

The two halves are installed separately, on purpose: the agent gets the
plugin (or MCP server), and you install the executor yourself.

**Executor (you):**

```sh
go install github.com/burma-shave/safe-triage/cmd/triage-exec@latest
```

Binaries go to `$(go env GOPATH)/bin` (usually `~/go/bin`). Add that directory
to your `PATH` if it isn't already:

```sh
echo 'export PATH="$HOME/go/bin:$PATH"' >> ~/.bashrc
```

**Agent, Claude Code plugin (recommended):** in Claude Code, run

```
/plugin install safe-triage --marketplace burma-shave/safe-triage
```

or, on Claude Code versions before 2.1.275:

```
/plugin marketplace add burma-shave/safe-triage
/plugin install safe-triage@safe-triage
```

The plugin adds the `triage` MCP server and a `/triage` command. It runs the
server with `go run github.com/burma-shave/safe-triage/cmd/triage-mcp@v<version>`,
so Go must be installed; the first start downloads and compiles it, which
takes a few seconds.

**Agent, other MCP clients:** install the server and configure your client to
run `triage-mcp` as a stdio server with no arguments (see step 5).

```sh
go install github.com/burma-shave/safe-triage/cmd/triage-mcp@latest
```

### 2. Tokens

| Credential | Permissions | Used by |
|---|---|---|
| Read token | **Issues: Read-only** | the agent, via `gh` |
| Write credential | can edit issues | `triage-exec` only |

Create the read token as a [fine-grained personal access token](https://github.com/settings/personal-access-tokens/new),
scoped to only the repositories you want to triage (GitHub adds
**Metadata: Read-only** automatically).

For the write credential, `triage-exec` uses your existing `gh` login by
default (see step 4), so you may not need to create anything.

### 3. Give the agent the read token

The agent should only ever see the read token. `gh` uses `GH_TOKEN` when it is
set, so set it in the agent's environment. For Claude Code, in the project's
`.claude/settings.local.json` (not committed):

```json
{
  "env": {
    "GH_TOKEN": "github_pat_...read-only..."
  }
}
```

Check what the agent will see: `GH_TOKEN=... gh api repos/OWNER/REPO/issues?per_page=1`
should work, and any attempt to modify an issue should fail with 403.

> **Important:** if the agent runs as your OS user, it can read anything you
> can, including `gh`'s own stored credentials (`gh auth login`) and other
> tokens in your environment or keychain. If your stored `gh` login has write
> access, the read-only `GH_TOKEN` only controls which token `gh` uses by
> default; it doesn't stop the agent from finding another one. For a real
> boundary, run the agent sandboxed (Claude Code's sandbox, a devcontainer, or
> a VM) or as a separate user, without access to your write-capable
> credentials.

### 4. Write credential for `triage-exec`

By default `triage-exec` uses the token from your `gh` login
(`gh auth token` for github.com). It deliberately ignores `GH_TOKEN` and
`GITHUB_TOKEN` when asking `gh`, because in a shell shared with the agent
those probably hold the read-only token.

To use a different token, set `TRIAGE_GITHUB_TOKEN`; it takes precedence. For
example, a fine-grained token with **Issues: Read and write** kept in a
password manager that requires unlocking:

```sh
TRIAGE_GITHUB_TOKEN="$(pass show github/triage-write)" triage-exec plan.md
```

The confirmation screen shows which one is in use (`Token: gh auth token
(github.com)` or `Token: TRIAGE_GITHUB_TOKEN`).

Either way, the write credential must be out of the agent's reach. With the
`gh` default that means the agent must not be able to use your `gh` login
(see the note in step 3).

### 5. Register the MCP server (without the plugin)

Skip this if you installed the Claude Code plugin.

Claude Code, for the current project:

```sh
claude mcp add triage -- triage-mcp
```

Use `-s user` to make it available in every project. If `~/go/bin` isn't on
the `PATH` Claude Code sees, give the full path, e.g.
`claude mcp add triage -- ~/go/bin/triage-mcp`. Verify with
`claude mcp get triage`.

Other MCP clients: run `triage-mcp` as a stdio server with no arguments.

## Usage

### 1. Ask the agent for a plan

Start a session in a working directory for the plan. With the plugin, run

```
/triage acme/widget open issues labelled needs-triage
```

or just ask, for example:

> Triage the open issues labelled `needs-triage` in acme/widget. Write the plan
> to plan.md.

The server's instructions tell the agent to read the format with
`plan_format`, investigate with `gh`, and then **discuss the issues with you
a few at a time**: what it found, what it proposes, and what it's unsure
about. It waits for your answers and only adds actions you've agreed to,
building up the plan (validated with `check_plan`) as the conversation goes.
If you'd rather it wrote the whole plan in one go, say so.

### 2. Review and iterate

Open `plan.md` in your editor or a Markdown preview. Each action looks like:

```markdown
## a2: add-labels #482 (widget sync crashes)

- why: Confirmed crash with a reliable repro.
- label: bug
- label: crash
```

Give feedback in the chat ("drop a3", "comment before closing #510",
"keep the original logs in the description"), or edit the file yourself.
Everything in the plan will run, so remove anything you don't want.

### 3. Execute

In your own terminal:

```sh
triage-exec plan.md
```

`triage-exec` prints the plan as it parsed it (invisible characters shown as
`<U+XXXX>`), followed by a summary:

```
3 actions on acme/widget: 1 edit-body, 1 comment, 1 add-labels
Token: gh auth token (github.com)

Type the repository name (acme/widget) to execute ALL actions above, or anything else to abort:
```

Typing the repository name runs every action in order. Anything else, or
Ctrl-C, aborts without changing anything. It refuses to start without a
terminal, so confirmation can't be piped in.

### 4. Check the result

Each run writes `plan.result.md` next to the plan:

```markdown
## a2: add-assignees #482 (widget sync crashes)

- status: failed
- error: 422 Validation Failed: invalid assignee "jdoe"
```

Execution stops at the first failure. To continue, give the result file to
the agent and ask it to update the plan (drop the succeeded actions, fix the
failed one), then run `triage-exec` again. Every action except `comment` is
safe to repeat.

Exit codes: `0` all succeeded, `1` aborted / failed / interrupted, `2` nothing
attempted (usage, missing token, no terminal, invalid plan).

## Plan format

A strict subset of Markdown: a `# Plan:` header with `repo` and `format`
fields, then one `## <id>: <type> #<issue> (<issue title>)` section per action, with
`- key: value` fields and an optional `>`-quoted body. Any other line is an
error.

| Action | Does |
|---|---|
| `edit-title` | Set the title |
| `edit-body` | Replace the whole description |
| `comment` | Add a comment |
| `close` / `reopen` | Close (`completed` or `not_planned`) or reopen |
| `add-labels` / `remove-labels` | Add or remove labels |
| `add-assignees` / `remove-assignees` | Add or remove assignees |
| `set-milestone` | Set a milestone by number, or `none` |

The complete reference given to agents is
[internal/plan/reference.md](internal/plan/reference.md); a full example is in
[internal/plan/testdata/example.md](internal/plan/testdata/example.md).

## Development

```sh
go test ./...                                              # all tests
go test ./internal/plan -run '^$' -fuzz FuzzRoundTrip      # fuzz the parser
go install ./cmd/...                                       # reinstall after changes
```

Releasing: bump `version` in `cmd/triage-mcp/main.go`,
`plugin/.claude-plugin/plugin.json`, and the `@v…` in `plugin/.mcp.json`
(`go test ./...` checks they agree), commit, then tag and push `v<version>`.

Layout:

```
cmd/triage-mcp/      MCP server (agent side, no credentials)
cmd/triage-exec/     executor CLI (privileged)
internal/plan/       plan parser, formatter, action types, agent reference
internal/executor/   GitHub REST client, action → API mapping, rendering
plugin/              Claude Code plugin (MCP config, /triage command)
.claude-plugin/      marketplace listing this repo's plugin
```

`triage-exec` and its packages use only the Go standard library; the MCP SDK is
linked only into `triage-mcp`.
