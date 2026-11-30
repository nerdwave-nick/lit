package mcp

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/nerdwave-nick/lit/internal/nwcli"
	"github.com/nerdwave-nick/lit/internal/protocol"
)

// command is lit-mcp's command line.
var command = &nwcli.Command{
	Name:    "lit-mcp",
	Summary: "Serve lit to agents as an MCP server over stdio",
	Description: `Serve lit as a Model Context Protocol server on stdin and stdout. Each tool is a
lit command group (issues, projects, claims, ...) and every call runs the lit
executable, so sessions, endpoints and output behave as on the command line.
LIT_SESSION and LIT_ENDPOINT in lit-mcp's environment reach every call.

With an agent host, calls run through lit workflow-session run as the calling
runtime's session (JSON output), which the host's SessionStart hook has bound
(lit setup-workflows). The runtime is the call's runtime_id, else Codex's
_meta.sessionId, else --runtime-id, else CLAUDE_CODE_SESSION_ID for Claude.
The host is --host, else claude when CLAUDE_CODE_SESSION_ID is set, which
Claude Code passes to the stdio servers it starts; --host none turns this off.`,
	Example: "  claude mcp add lit -- lit-mcp\n  codex mcp add lit -- lit-mcp --host codex\n  lit-mcp --cli /usr/local/bin/lit --format json",
	Flags: []nwcli.Flag{
		{Name: "cli", Usage: "Optional lit `EXECUTABLE` (default: lit next to lit-mcp, then on PATH)", Value: nwcli.Value{Kind: nwcli.Path}},
		{Name: "host", Usage: "Optional agent `HOST` whose runtime sessions calls run as: codex, claude or none (default: claude under Claude Code, else none)",
			Value: nwcli.Value{Kind: nwcli.Choice, Choices: []string{"codex", "claude", "none"}}},
		{Name: "runtime-id", Usage: "Optional runtime session `ID` for calls that carry none; needs a host"},
		{Name: "format", Usage: "Optional output `FORMAT` added when a call names none: markdown (default), json, cli, or session for the session preference",
			Value: nwcli.Value{Kind: nwcli.Choice, Choices: []string{"markdown", "json", "cli", "session"}}},
		{Name: "version", Short: "v", Switch: true, Usage: "version for lit-mcp"},
	},
}

// Main runs lit-mcp with lit's command tree and returns its exit status.
func Main(args []string, grammar *nwcli.Command, stdin io.Reader, stdout, stderr io.Writer) int {
	p, err := command.Parse(args)
	switch {
	case err != nil:
		fmt.Fprintln(stderr, "lit-mcp:", err)
		return 2
	case p.Help:
		command.WriteHelp(stdout)
		return 0
	case len(p.Flags["version"]) > 0:
		fmt.Fprintln(stdout, protocol.ReleaseVersion)
		return 0
	}
	one := func(name, fallback string) string {
		if v := p.Flags[name]; len(v) > 0 {
			return v[0]
		}
		return fallback
	}
	claude := os.Getenv("CLAUDE_CODE_SESSION_ID")
	host := one("host", "")
	if host == "" && claude != "" {
		host = "claude"
	}
	if host == "none" {
		host = ""
	}
	r := &Runner{CLI: one("cli", ""), Host: host, RuntimeID: one("runtime-id", ""), Format: one("format", "markdown"), Grammar: grammar}
	if r.RuntimeID == "" && host == "claude" {
		r.RuntimeID = claude
	}
	if r.Format == "session" {
		r.Format = ""
	}
	if r.RuntimeID != "" && r.Host == "" {
		fmt.Fprintln(stderr, "lit-mcp: --runtime-id needs --host codex or --host claude")
		return 2
	}
	if r.CLI == "" {
		if r.CLI, err = FindCLI(); err != nil {
			fmt.Fprintln(stderr, "lit-mcp:", err)
			return 2
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	s := &Server{Name: "lit", Version: protocol.ReleaseVersion, Tools: Tools(grammar), Run: r.Run}
	if err := s.Serve(ctx, stdin, stdout); err != nil {
		fmt.Fprintln(stderr, "lit-mcp:", err)
		return 1
	}
	return 0
}
