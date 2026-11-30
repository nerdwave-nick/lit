package mcp

import (
	"fmt"
	"strings"

	"github.com/nerdwave-nick/lit/internal/nwcli"
)

// excluded are the lit commands that are not offered as tools: they install
// or serve agent hosts, open a terminal UI, print shell scripts, or manage
// runtime associations, which lit-mcp does through --host and runtime_id.
var excluded = map[string]bool{"completion": true, "hook": true, "setup-workflows": true, "tui": true, "workflow-session": true}

// Tool is one MCP tool: a top-level lit command, or a command group whose
// subcommand the caller names in the command argument.
type Tool struct {
	Name        string
	Description string
	Commands    []string // subcommands of a group; empty for a leaf command
	grammar     *nwcli.Command
}

// Tools derives the tools from lit's command tree, in its order.
func Tools(root *nwcli.Command) []Tool {
	out := []Tool{}
	for _, c := range root.Commands {
		if excluded[c.Name] {
			continue
		}
		t := Tool{Name: c.Name, grammar: c}
		var b strings.Builder
		fmt.Fprintf(&b, "%s. Runs `lit %s", strings.TrimSuffix(c.Summary, "."), c.Name)
		if len(c.Commands) == 0 {
			b.WriteString(" ARGS...`.\n")
			describe(&b, "Usage: "+c.Name, c, false)
		} else {
			b.WriteString(" COMMAND ARGS...`. Commands:\n")
			for _, sub := range c.Commands {
				t.Commands = append(t.Commands, sub.Name)
				describe(&b, "- "+sub.Name, sub, true)
			}
		}
		b.WriteString("Set help to read the full --help of a command before first use.")
		t.Description = b.String()
		out = append(out, t)
	}
	return out
}

// describe writes one line for a leaf command: its operands, optionally its
// summary, and its flags, with an item flag's fields after it.
func describe(b *strings.Builder, head string, c *nwcli.Command, summary bool) {
	b.WriteString(head)
	if c.Operands.Usage != "" {
		b.WriteString(" " + c.Operands.Usage)
	}
	if summary {
		b.WriteString(": " + strings.TrimSuffix(c.Summary, ".") + ".")
	} else {
		b.WriteString(".")
	}
	plain, items := []string{}, []string{}
	for _, f := range c.Flags {
		if len(f.Fields) == 0 {
			plain = append(plain, flagSyntax(f))
			continue
		}
		fields := []string{}
		for _, field := range f.Fields {
			fields = append(fields, flagSyntax(field))
		}
		items = append(items, fmt.Sprintf("each %s begins an item with %s", flagSyntax(f), strings.Join(fields, ", ")))
	}
	if len(plain) > 0 {
		b.WriteString(" Flags: " + strings.Join(plain, ", ") + ".")
	}
	for _, item := range items {
		b.WriteString(" " + strings.ToUpper(item[:1]) + item[1:] + ".")
	}
	b.WriteString("\n")
}

// flagSyntax renders --name VALUE, marking repeatable flags with "...".
func flagSyntax(f nwcli.Flag) string {
	s := "--" + f.Name
	if !f.Switch {
		s += " " + valueName(f)
	}
	if f.Repeat == nwcli.Many {
		s += "..."
	}
	return s
}

// valueName is the `quoted` word of a flag's usage, the choices of a choice
// flag, or VALUE.
func valueName(f nwcli.Flag) string {
	if f.Value.Kind == nwcli.Choice {
		return strings.Join(f.Value.Choices, "|")
	}
	if i := strings.Index(f.Usage, "`"); i >= 0 {
		if j := strings.Index(f.Usage[i+1:], "`"); j > 0 {
			return f.Usage[i+1 : i+1+j]
		}
	}
	return "VALUE"
}

// schema is the tool's JSON input schema.
func (t Tool) schema() map[string]any {
	props := map[string]any{
		"args": map[string]any{
			"type":  "array",
			"items": map[string]any{"type": "string"},
			"description": "Operands and flags after the command, in command-line order, one array element per shell word " +
				"(no quoting needed), for example [\"--issue\", \"Fix the parser\", \"--content\", \"Body text\"]. " +
				"Order matters: an item flag begins an item and the fields after it describe that item.",
		},
		"help": map[string]any{
			"type":        "boolean",
			"description": "Return the command's --help instead of running it.",
		},
		"runtime_id": map[string]any{
			"type": "string",
			"description": "Agent runtime session ID to run the command as, through `lit workflow-session run` " +
				"(fixed session, endpoint and JSON output). Rarely needed: the calling runtime is detected. " +
				"Needs a server host (--host, or Claude Code's environment).",
		},
	}
	required := []string{}
	if len(t.Commands) > 0 {
		props["command"] = map[string]any{"type": "string", "enum": t.Commands, "description": "The " + t.Name + " subcommand to run."}
		required = append(required, "command")
	}
	return map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
}

// accepts reports whether the command at path takes the flag name, including
// flags inherited from the root.
func accepts(root *nwcli.Command, path []string, name string) bool {
	c := root.Resolve(path...)
	if c == nil {
		return false
	}
	_, ok := c.Flag(name)
	return ok
}
