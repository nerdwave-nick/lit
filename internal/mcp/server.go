// Package mcp serves lit to agents as a Model Context Protocol server over
// stdio. Every tool call runs the lit command-line client; the server keeps
// no tracker state of its own.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"sync"
)

// protocolVersions are the MCP revisions this server speaks, newest first.
var protocolVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

const instructions = `lit tracks projects, issues, milestones, comments and work claims for people and coding agents.
Each tool runs one lit command group (issues, projects, claims, ...) with the arguments you give, exactly as the lit CLI would; set help to read a command's full --help.
Pass flags and operands as an args array in command-line order, one element per word. Item flags such as --issue on issues create begin an atomic item; the fields after them describe it.
Session: when the server knows the agent host, calls run as the calling agent runtime's lit session (lit workflow-session run) with JSON output: Claude Code's session comes from the server's environment, Codex's from each call's _meta; runtime_id overrides it. Otherwise calls use the server's environment (LIT_SESSION, or --session in args). Never invent a session or project; when lit reports none is selected, ask.
A nonzero exit is returned as a tool error with lit's own message. Exit status 4 means a mutation's outcome is uncertain: inspect it with transactions status before retrying.`

// Server answers MCP requests on one stdio connection.
type Server struct {
	Name, Version string
	Tools         []Tool
	Run           func(context.Context, Call) Result

	out      io.Writer
	writeMu  sync.Mutex
	mu       sync.Mutex
	inflight map[string]context.CancelFunc
	wg       sync.WaitGroup
}

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// JSON-RPC error codes.
const (
	parseError     = -32700
	invalidRequest = -32600
	methodNotFound = -32601
	invalidParams  = -32602
)

// Serve reads newline-delimited JSON-RPC messages from in until it ends or
// ctx is done, and writes responses to out. Tool calls run concurrently.
// When input ends, the calls still running finish and are answered, so a
// mutation is not cut short; when ctx ends, they are cancelled.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	s.out, s.inflight = out, map[string]context.CancelFunc{}
	defer s.wg.Wait()
	type read struct {
		line []byte
		err  error
	}
	lines := make(chan read)
	go func() {
		r := bufio.NewReader(in)
		for {
			line, err := r.ReadBytes('\n')
			select {
			case lines <- read{line, err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	for {
		var next read
		select {
		case <-ctx.Done():
			return nil
		case next = <-lines:
		}
		if line := bytes.TrimSpace(next.line); len(line) > 0 {
			s.handle(ctx, line)
		}
		if next.err != nil {
			if errors.Is(next.err, io.EOF) {
				return nil
			}
			return next.err
		}
	}
}

func (s *Server) handle(ctx context.Context, line []byte) {
	var req request
	if err := json.Unmarshal(line, &req); err != nil {
		s.reply(json.RawMessage("null"), nil, &rpcError{parseError, "parse error: " + err.Error()})
		return
	}
	notification := len(req.ID) == 0 || string(req.ID) == "null"
	if req.JSONRPC != "2.0" || req.Method == "" {
		if !notification {
			s.reply(req.ID, nil, &rpcError{invalidRequest, "invalid JSON-RPC 2.0 request"})
		}
		return
	}
	if notification {
		if req.Method == "notifications/cancelled" {
			var p struct {
				RequestID json.RawMessage `json:"requestId"`
			}
			if json.Unmarshal(req.Params, &p) == nil {
				s.cancel(string(p.RequestID))
			}
		}
		return
	}
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		version := protocolVersions[0]
		if slices.Contains(protocolVersions, p.ProtocolVersion) {
			version = p.ProtocolVersion
		}
		s.reply(req.ID, map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": s.Name, "version": s.Version},
			"instructions":    instructions,
		}, nil)
	case "ping":
		s.reply(req.ID, map[string]any{}, nil)
	case "tools/list":
		tools := []map[string]any{}
		for _, t := range s.Tools {
			tools = append(tools, map[string]any{"name": t.Name, "description": t.Description, "inputSchema": t.schema()})
		}
		s.reply(req.ID, map[string]any{"tools": tools}, nil)
	case "tools/call":
		s.call(ctx, req)
	default:
		s.reply(req.ID, nil, &rpcError{methodNotFound, "method not found: " + req.Method})
	}
}

// call validates a tool call and runs it in the background.
func (s *Server) call(ctx context.Context, req request) {
	var p struct {
		Name      string `json:"name"`
		Arguments struct {
			Command   string   `json:"command"`
			Args      []string `json:"args"`
			Help      bool     `json:"help"`
			RuntimeID string   `json:"runtime_id"`
		} `json:"arguments"`
		Meta struct {
			SessionID string `json:"sessionId"`
		} `json:"_meta"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		s.reply(req.ID, nil, &rpcError{invalidParams, "invalid tools/call params: " + err.Error()})
		return
	}
	i := slices.IndexFunc(s.Tools, func(t Tool) bool { return t.Name == p.Name })
	if i < 0 {
		s.reply(req.ID, nil, &rpcError{invalidParams, "unknown tool: " + p.Name})
		return
	}
	t, a := s.Tools[i], p.Arguments
	path := []string{t.Name}
	switch {
	case len(t.Commands) > 0 && !slices.Contains(t.Commands, a.Command):
		s.reply(req.ID, toolResult(Result{Text: "command must be one of: " + join(t.Commands), IsError: true}), nil)
		return
	case len(t.Commands) > 0:
		path = append(path, a.Command)
	case a.Command != "":
		s.reply(req.ID, toolResult(Result{Text: t.Name + " has no subcommands; pass everything in args", IsError: true}), nil)
		return
	}
	key := string(req.ID)
	callCtx, cancel := context.WithCancel(ctx)
	s.mu.Lock()
	s.inflight[key] = cancel
	s.mu.Unlock()
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() {
			s.mu.Lock()
			delete(s.inflight, key)
			s.mu.Unlock()
			cancel()
		}()
		res := s.Run(callCtx, Call{Path: path, Args: a.Args, Help: a.Help, RuntimeID: a.RuntimeID, MetaID: p.Meta.SessionID})
		s.reply(req.ID, toolResult(res), nil)
	}()
}

func (s *Server) cancel(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cancel, ok := s.inflight[key]; ok {
		cancel()
	}
}

func toolResult(r Result) map[string]any {
	return map[string]any{"content": []map[string]any{{"type": "text", "text": r.Text}}, "isError": r.IsError}
}

func join(values []string) string {
	b, _ := json.Marshal(values)
	return string(b)
}

// reply writes one response line; writes from concurrent calls never interleave.
func (s *Server) reply(id json.RawMessage, result any, rerr *rpcError) {
	msg := map[string]any{"jsonrpc": "2.0", "id": id}
	if rerr != nil {
		msg["error"] = rerr
	} else {
		msg["result"] = result
	}
	b, err := json.Marshal(msg)
	if err != nil {
		b, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "error": rpcError{-32603, err.Error()}})
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, _ = s.out.Write(append(b, '\n'))
}
