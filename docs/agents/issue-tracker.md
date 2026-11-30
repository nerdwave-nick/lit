# Issue tracker

Use `lit` to coordinate projects, issues, and work claims with a tracker selected
for the current task. Follow the installed `lit` skill and executable help for
connection and command syntax. Agents may use the same commands through the
`lit-mcp` MCP tools ([MCP server](../mcp.md)). Do not infer a live endpoint,
project, or session from this source checkout.

See [installation](../installation.md) for service setup and client connections,
[CLI help](../cli-help.md) for command usage, and
[verification](../development/testing.md) for isolated development checks.

Milestones are optional named worksets in a single project. Use their explicit
membership when a planning or orchestration task names a milestone; do not infer
members from issue parentage. External blockers remain dependencies without
becoming milestone members.

Keep local planning notes, agent transcripts, and private tracker state outside
version control. `.scratch/` is ignored for local working notes.
