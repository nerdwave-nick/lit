# MCP server (lit-mcp)

`lit-mcp` serves lit to agents as a [Model Context Protocol](https://modelcontextprotocol.io)
server over stdio. It is a thin layer over the CLI: every tool call runs the `lit`
executable, so sessions, endpoints, output formats, errors and exit statuses are
exactly those of the command line. It keeps no tracker state and never starts the
service.

## Install and register

Build it with the other clients and install it next to `lit` (`lit-mcp` looks for
`lit` in its own directory first, then on `PATH`; `--cli PATH` names another):

```sh
go install ./cmd/lit ./cmd/lit-mcp
claude mcp add lit -- lit-mcp              # Claude Code
codex mcp add lit -- lit-mcp --host codex  # Codex
```

## Tools

Each tool is a lit command group or top-level command: `issues`, `projects`,
`milestones`, `comments`, `claims`, `session`, `transactions`, `search`, `grep`,
`context`, `connect`, `disconnect` and `version`. Their descriptions are generated
from lit's command grammar, so they list every subcommand, operand and flag of the
installed version. `completion`, `hook`, `setup-workflows`, `tui` and
`workflow-session` are not offered.

| Argument | Meaning |
|---|---|
| `command` | The subcommand of a group, for example `list` for `issues`. |
| `args` | Operands and flags after the command, in command-line order, one element per word. No shell quoting. |
| `help` | Return the command's `--help` instead of running it. |
| `runtime_id` | Run as this agent runtime's session (see below). Rarely needed. |

`{"command": "create", "args": ["--issue", "Fix the parser", "--content", "Body", "--label", "bug"]}`
on `issues` runs `lit issues create --issue 'Fix the parser' --content Body --label bug`.
Item flags keep their meaning: each `--issue` begins another atomic item.

A nonzero exit is a tool error whose text starts with `lit exited with status N`
and keeps lit's output and standard error (for example the error envelope). Exit
status 4 means a mutation's outcome is uncertain; inspect it with `transactions
status` before retrying. Calls that write content take it in `--content`;
`--content-file -` and `--file -` have no standard input to read.

## Sessions

With an agent host, every call runs through `lit workflow-session --host HOST
--runtime-id ID run -- …` as the calling agent runtime's session, the one its
SessionStart hook bound (see [session hooks](installation.md#session-hooks)). That
session's selected project applies, the output is JSON, and `--session`,
`--endpoint`, `--format` and `connect` are refused, as for `workflow-session run`.
Calls of one runtime run one at a time, since its association takes a lock.

- **Claude Code** passes `CLAUDE_CODE_SESSION_ID` to the stdio servers it starts,
  one per session. `lit-mcp` then uses host `claude` and that runtime without
  configuration.
- **Codex** sends the root session in each call's `_meta.sessionId`; start the
  server with `--host codex`.

The runtime is the call's `runtime_id`, else Codex's `_meta.sessionId`, else
`--runtime-id`, else `CLAUDE_CODE_SESSION_ID`. Claude Code's subagents share their
conversation's server and environment, so their calls run as the conversation's
session unless they pass `runtime_id`: a subagent registered with
`lit workflow-session … subagent` passes its own runtime ID on every call. Without a host (`--host none`, or
neither flag nor Claude environment), calls run as plain `lit` commands with the
server's environment: `LIT_SESSION` and `LIT_ENDPOINT`, or `--session` in `args`.
Their output format is `--format` (default `markdown`, which keeps full text);
`--format session` leaves it to the session preference, and a `--format` in
`args` always wins.

## Protocol

Newline-delimited JSON-RPC 2.0 on stdin and stdout, protocol revisions 2025-11-25,
2025-06-18, 2025-03-26 and 2024-11-05, with the `tools` capability only. Calls run
concurrently; `notifications/cancelled` stops a running call (its `lit` process is
killed). When standard input ends, running calls finish and are answered before the
server exits; SIGINT or SIGTERM cancels them.
