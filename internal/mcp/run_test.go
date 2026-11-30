package mcp

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/nerdwave-nick/lit/internal/cli"
)

func TestArgv(t *testing.T) {
	g := cli.Grammar()
	cases := []struct {
		name   string
		runner *Runner
		call   Call
		want   string
	}{
		{"default format", &Runner{Format: "markdown"}, Call{Path: []string{"issues", "list"}, Args: []string{"--state", "open"}},
			"issues list --format markdown --state open"},
		{"caller format wins", &Runner{Format: "markdown"}, Call{Path: []string{"issues", "get"}, Args: []string{"X", "--format=json"}},
			"issues get X --format=json"},
		{"session preference", &Runner{}, Call{Path: []string{"search"}, Args: []string{"q"}}, "search q"},
		{"help", &Runner{Host: "claude", RuntimeID: "r", Format: "json"}, Call{Path: []string{"claims", "acquire"}, Help: true},
			"claims acquire --help"},
		{"claude runtime", &Runner{Host: "claude", RuntimeID: "r", Format: "markdown"}, Call{Path: []string{"issues", "list"}, Args: []string{"--all"}},
			"workflow-session --host claude --runtime-id r run -- issues list --all"},
		{"named runtime wins", &Runner{Host: "codex", RuntimeID: "r"}, Call{Path: []string{"version"}, RuntimeID: "named", MetaID: "meta"},
			"workflow-session --host codex --runtime-id named run -- version"},
		{"codex meta", &Runner{Host: "codex", RuntimeID: "r"}, Call{Path: []string{"version"}, MetaID: "meta"},
			"workflow-session --host codex --runtime-id meta run -- version"},
		{"meta ignored for claude", &Runner{Host: "claude", RuntimeID: "r"}, Call{Path: []string{"version"}, MetaID: "meta"},
			"workflow-session --host claude --runtime-id r run -- version"},
	}
	for _, c := range cases {
		c.runner.Grammar = g
		got, err := c.runner.argv(c.call, c.runner.runtimeID(c.call))
		if err != nil || strings.Join(got, " ") != c.want {
			t.Errorf("%s: %q, %v; want %q", c.name, got, err, c.want)
		}
	}
	r := &Runner{Grammar: g}
	c := Call{Path: []string{"version"}, RuntimeID: "x"}
	if _, err := r.argv(c, r.runtimeID(c)); err == nil {
		t.Error("runtime_id without a host was accepted")
	}
}

// fakeLit writes a shell script standing in for lit.
func fakeLit(t *testing.T, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script stand-in")
	}
	path := filepath.Join(t.TempDir(), "lit")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRunReportsOutputAndExitStatus(t *testing.T) {
	r := &Runner{CLI: fakeLit(t, `echo "args: $*"; echo warning >&2; [ "$1" = fail ] && exit 4; exit 0`), Grammar: cli.Grammar()}
	ok := r.Run(context.Background(), Call{Path: []string{"version"}})
	if ok.IsError || ok.Text != "args: version\nstderr:\nwarning\n" {
		t.Errorf("success: %+v", ok)
	}
	bad := r.Run(context.Background(), Call{Path: []string{"fail"}})
	if !bad.IsError || !strings.HasPrefix(bad.Text, "lit exited with status 4\nargs: fail") {
		t.Errorf("failure: %+v", bad)
	}
}

func TestRuntimeCallsRunOneAtATime(t *testing.T) {
	dir := t.TempDir()
	// The stand-in fails when another call of the same runtime holds its lock,
	// as lit's association lock does.
	script := `mkdir "` + dir + `/lock" 2>/dev/null || { echo busy; exit 1; }; sleep 0.05; rmdir "` + dir + `/lock"; echo done`
	r := &Runner{CLI: fakeLit(t, script), Host: "claude", RuntimeID: "r", Grammar: cli.Grammar()}
	results := make(chan Result)
	for range 4 {
		go func() { results <- r.Run(context.Background(), Call{Path: []string{"version"}}) }()
	}
	texts := []string{}
	for range 4 {
		texts = append(texts, (<-results).Text)
	}
	if slices.ContainsFunc(texts, func(s string) bool { return s != "done\n" }) {
		t.Errorf("results %q", texts)
	}
}
