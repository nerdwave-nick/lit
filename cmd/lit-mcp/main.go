// Command lit-mcp serves lit to agents as an MCP server over stdio; every tool
// call runs the lit command-line client.
package main

import (
	"os"

	"github.com/nerdwave-nick/lit/internal/cli"
	"github.com/nerdwave-nick/lit/internal/mcp"
)

func main() { os.Exit(mcp.Main(os.Args[1:], cli.Grammar(), os.Stdin, os.Stdout, os.Stderr)) }
