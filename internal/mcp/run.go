package mcp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/nerdwave-nick/lit/internal/nwcli"
)

// Runner runs lit commands through the lit executable.
type Runner struct {
	CLI       string // lit executable
	Host      string // agent host for runtime sessions: codex or claude; "" disables them
	RuntimeID string // runtime session ID for calls that name none and carry none in _meta
	Format    string // output format added when a call names none; "" keeps the session preference
	Grammar   *nwcli.Command

	mu    sync.Mutex
	locks map[string]*sync.Mutex // one per runtime: its association allows one command at a time
}

// Call is one tool invocation.
type Call struct {
	Path      []string // lit command path, for example issues list
	Args      []string
	Help      bool
	RuntimeID string // named by the caller
	MetaID    string // Codex root session ID from the request's _meta.sessionId
}

// runtimeID picks the runtime a call runs as: the one it names, the Codex
// session in its _meta, then the server's default. Calls without a host run
// as the environment's session.
func (r *Runner) runtimeID(c Call) string {
	switch {
	case r.Host == "":
		return c.RuntimeID
	case c.RuntimeID != "":
		return c.RuntimeID
	case r.Host == "codex" && c.MetaID != "":
		return c.MetaID
	}
	return r.RuntimeID
}

// lock serializes the commands of one runtime, whose lit association takes
// an exclusive lock and refuses a second command while one runs.
func (r *Runner) lock(id string) func() {
	r.mu.Lock()
	if r.locks == nil {
		r.locks = map[string]*sync.Mutex{}
	}
	l, ok := r.locks[id]
	if !ok {
		l = &sync.Mutex{}
		r.locks[id] = l
	}
	r.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// Result is what lit printed and how it exited.
type Result struct {
	Text    string
	IsError bool
}

// argv returns the lit arguments for a call.
func (r *Runner) argv(c Call, id string) ([]string, error) {
	if c.Help {
		return append(append([]string{}, c.Path...), "--help"), nil
	}
	if id != "" {
		if r.Host == "" {
			return nil, errors.New("runtime_id needs lit-mcp started with --host codex or --host claude")
		}
		// workflow-session run fixes the session, endpoint and format (JSON).
		out := []string{"workflow-session", "--host", r.Host, "--runtime-id", id, "run", "--"}
		return append(append(out, c.Path...), c.Args...), nil
	}
	out := append([]string{}, c.Path...)
	if r.Format != "" && !names(c.Args, "--format") && accepts(r.Grammar, c.Path, "format") {
		out = append(out, "--format", r.Format)
	}
	return append(out, c.Args...), nil
}

// names reports whether args give the flag, as --flag VALUE or --flag=VALUE,
// before any -- separator.
func names(args []string, flag string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if a == flag || strings.HasPrefix(a, flag+"=") {
			return true
		}
	}
	return false
}

// Run runs lit for a call. A nonzero exit is a tool error whose text keeps
// lit's own output, so the caller sees the error envelope.
func (r *Runner) Run(ctx context.Context, c Call) Result {
	id := r.runtimeID(c)
	argv, err := r.argv(c, id)
	if err != nil {
		return Result{Text: err.Error(), IsError: true}
	}
	if id != "" && !c.Help {
		defer r.lock(id)()
	}
	cmd := exec.CommandContext(ctx, r.CLI, argv...)
	cmd.WaitDelay = time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	text := stdout.String()
	if s := strings.TrimSpace(stderr.String()); s != "" {
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		text += "stderr:\n" + s + "\n"
	}
	if err == nil {
		return Result{Text: text}
	}
	if ctx.Err() != nil {
		return Result{Text: "lit was interrupted (" + ctx.Err().Error() + "); a mutation may or may not have been applied, check with transactions status.\n" + text, IsError: true}
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return Result{Text: fmt.Sprintf("lit exited with status %d\n%s", exit.ExitCode(), text), IsError: true}
	}
	return Result{Text: "running lit: " + err.Error(), IsError: true}
}

// FindCLI returns the lit executable next to this one, or lit on PATH.
func FindCLI() (string, error) {
	name := "lit"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if self, err := os.Executable(); err == nil {
		sibling := filepath.Join(filepath.Dir(self), name)
		if info, err := os.Stat(sibling); err == nil && !info.IsDir() {
			return sibling, nil
		}
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return "", errors.New("lit executable not found next to lit-mcp or on PATH; pass --cli PATH")
	}
	return path, nil
}
